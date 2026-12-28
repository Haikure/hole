#include "HolePlugin.h"

#include <QCryptographicHash>
#include <QDir>
#include <QFile>
#include <QFileInfo>
#include <QJsonDocument>
#include <QJsonArray>
#include <QJsonParseError>
#include <QLocalSocket>
#include <QProcessEnvironment>
#include <QSaveFile>
#include <QScopeGuard>

#include <cerrno>
#include <cstddef>
#include <cstring>
#include <dlfcn.h>
#include <sys/socket.h>
#include <sys/un.h>
#include <unistd.h>

namespace {
QString pluginDirectoryFromAddress(void* address) {
    Dl_info info{};
    if (dladdr(address, &info) == 0 || info.dli_fname == nullptr) return {};
    return QFileInfo(QString::fromLocal8Bit(info.dli_fname)).absolutePath();
}

QString mappingFailureText(const QJsonObject& event) {
    const QString kind = event.value(QStringLiteral("kind")).toString();
    QStringList parts{kind == QStringLiteral("listener") ? QStringLiteral("本地监听失败")
        : kind == QStringLiteral("session") ? QStringLiteral("映射会话失败") : QStringLiteral("映射失败")};
    for (const auto& field : {qMakePair(QStringLiteral("mapping_id"), QStringLiteral("映射 ")),
                             qMakePair(QStringLiteral("protocol"), QStringLiteral("协议 ")),
                             qMakePair(QStringLiteral("session_id"), QStringLiteral("会话 ")),
                             qMakePair(QStringLiteral("stage"), QStringLiteral("阶段 ")),
                             qMakePair(QStringLiteral("target"), QStringLiteral("目标 "))}) {
        const QString value = event.value(field.first).toString();
        if (!value.isEmpty()) parts.append(field.second + value);
    }
    const QJsonObject fault = event.value(QStringLiteral("error")).toObject();
    const QString code = fault.value(QStringLiteral("code")).toString();
    const QString message = fault.value(QStringLiteral("message")).toString();
    if (!code.isEmpty()) parts.append(code);
    if (!message.isEmpty()) parts.append(message);
    return parts.join(QStringLiteral(" · "));
}
}

HolePlugin::HolePlugin(QObject* parent) : QObject(parent) {
    m_pluginDirectory = pluginDirectoryFromAddress(reinterpret_cast<void*>(&init_plugin));
    m_connectTimer.setInterval(75);
    connect(&m_connectTimer, &QTimer::timeout, this, &HolePlugin::tryAttachBackground);
    m_reloadTimer.setSingleShot(true);
    connect(&m_reloadTimer, &QTimer::timeout, this, [this] {
        if (m_state == QStringLiteral("attaching")) {
            failReload(QStringLiteral("接管后台核心超时，请重新接管"), true);
        } else if (m_socket || m_connectTimer.isActive()) {
            failReload(m_reloadStopping ? QStringLiteral("后台核心未确认退出，请重新接管后重试")
                                        : QStringLiteral("后台核心连接超时，请检查核心版本和执行权限"));
        } else if (m_reloadStopping) {
            if (m_process) m_process->kill();
        } else if (m_reloading) {
            failReload(QStringLiteral("新核心握手超时，请检查核心文件后重试"));
            if (m_process) m_process->kill();
        }
    });
    m_natPunchProcessTimer.setSingleShot(true);
    m_natPunchProcessTimer.setInterval(5000);
    connect(&m_natPunchProcessTimer, &QTimer::timeout, this, [this] {
        const QString id = m_natPunchProcessRequestId;
        m_natPunchProcessRequestId.clear();
        emit natPunchProcessFailed(id, QStringLiteral("过程记录读取超时"));
    });
    m_natPunchExportTimer.setSingleShot(true);
    m_natPunchExportTimer.setInterval(30000);
    connect(&m_natPunchExportTimer, &QTimer::timeout, this, [this] {
        const QString id = m_natPunchExportRequestId;
        m_natPunchExportRequestId.clear();
        emit natPunchProcessExportFailed(id, QStringLiteral("打洞过程导出超时，请检查存储后重试"));
    });
    loadConfig();
}

HolePlugin::~HolePlugin() {
    m_connectTimer.stop();
    m_reloadTimer.stop();
    m_natPunchProcessTimer.stop();
    m_natPunchExportTimer.stop();
    m_reloading = m_reloadStopping = m_resumeAfterReload = false;
    if (m_socket) {
        // PenMods writes .disabled before disabling or uninstalling a plugin.
        // A normal host exit only releases the control connection.
        disconnect(m_socket, nullptr, this, nullptr);
        if (QFileInfo::exists(QDir(m_pluginDirectory).filePath(QStringLiteral(".disabled"))))
            sendRequest(QStringLiteral("shutdown"));
        m_socket->flush();
        if (m_socket->bytesToWrite()) m_socket->waitForBytesWritten(200);
        delete m_socket;
        m_socket = nullptr;
    }
    if (!m_process) return;
    // Teardown must never dispatch finished() into the reload path.
    disconnect(m_process, nullptr, this, nullptr);
    if (m_process->state() != QProcess::NotRunning) {
        sendRequest(QStringLiteral("shutdown"));
        if (!m_process->waitForFinished(2000)) {
            m_process->kill();
            m_process->waitForFinished(2000);
        }
    }
    delete m_process;
}

void HolePlugin::setServerUrl(const QString& value) {
    if (m_serverUrl == value) return;
    m_serverUrl = value.trimmed();
    emit configChanged();
}

void HolePlugin::setConfigJson(const QString& value) {
    if (m_configJson == value) return;
    m_configJson = value;
    emit configChanged();
}

void HolePlugin::setMappingStateJson(const QString& value) {
    if (m_mappingStateJson == value) return;
    m_mappingStateJson = value;
    emit configChanged();
}

void HolePlugin::setTurnStateJson(const QString& value) {
    if (m_turnStateJson == value) return;
    m_turnStateJson = value;
    emit configChanged();
}

void HolePlugin::setState(const QString& value) {
    if (m_state == value) return;
    m_state = value;
    emit stateChanged();
}

void HolePlugin::setError(const QString& value) {
    m_mappingFailureEvent = {};
    if (m_lastError == value) return;
    m_lastError = value;
    emit lastErrorChanged();
}

void HolePlugin::setMappingError(QJsonObject event) {
    setError(mappingFailureText(event));
    m_mappingFailureEvent = event;
}

void HolePlugin::updateMappingError(const QJsonObject& snapshot) {
    if (!snapshot.contains(QStringLiteral("mappings"))) return;
    // Polling must not replace a configuration/RPC error with an older fault.
    if (!m_lastError.isEmpty() && m_mappingFailureEvent.isEmpty()) return;
    QJsonObject first;
    for (const auto& value : snapshot.value(QStringLiteral("mappings")).toArray()) {
        const QJsonObject mapping = value.toObject();
        const QJsonObject listener = mapping.value(QStringLiteral("listener")).toObject();
        for (const QString& kind : {QStringLiteral("mapping"), QStringLiteral("listener")}) {
            const QJsonObject source = kind == QStringLiteral("listener") ? listener : mapping;
            const QJsonObject fault = source.value(QStringLiteral("error")).toObject();
            if (fault.isEmpty()) continue;
            const QString code = fault.value(QStringLiteral("code")).toString();
            const bool session = kind == QStringLiteral("mapping")
                && (code.startsWith(QStringLiteral("service_")) || code.startsWith(QStringLiteral("session_")));
            QJsonObject event{
                {QStringLiteral("kind"), session ? QStringLiteral("session") : kind}, {QStringLiteral("mapping_id"), mapping.value(QStringLiteral("id"))},
                {QStringLiteral("protocol"), mapping.value(QStringLiteral("protocol"))}, {QStringLiteral("error"), fault},
                {QStringLiteral("target"), source.value(kind == QStringLiteral("listener") ? QStringLiteral("address") : QStringLiteral("endpoint"))}
            };
            if (kind == QStringLiteral("listener")) event.insert(QStringLiteral("stage"), QStringLiteral("listen"));
            const QString currentKind = m_mappingFailureEvent.value(QStringLiteral("kind")).toString();
            if ((event.value(QStringLiteral("kind")).toString() == currentKind || (kind == QStringLiteral("mapping") && currentKind == QStringLiteral("session")))
                && event.value(QStringLiteral("mapping_id")) == m_mappingFailureEvent.value(QStringLiteral("mapping_id"))) {
                // The snapshot has no session/stage fields; keep the event's
                // richer context while the same mapping still reports a fault.
                if (fault == m_mappingFailureEvent.value(QStringLiteral("error")).toObject())
                    setMappingError(m_mappingFailureEvent);
                else setMappingError(event);
                return;
            }
            if (first.isEmpty()) first = event;
        }
    }
    if (!first.isEmpty()) setMappingError(first);
    else if (!m_mappingFailureEvent.isEmpty()) setError({});
}

QString HolePlugin::configPath() const {
    return QDir(m_pluginDirectory).filePath(QStringLiteral("config.json"));
}

bool HolePlugin::saveConfig() {
    QJsonParseError error{};
    const QJsonDocument config = QJsonDocument::fromJson(m_configJson.toUtf8(), &error);
    if (error.error != QJsonParseError::NoError || !config.isObject() || m_serverUrl.isEmpty()) {
        setError(QStringLiteral("配置或信令地址无效，无法保存"));
        return false;
    }

    QJsonObject root;
    root.insert(QStringLiteral("background_enabled"), m_backgroundEnabled);
    root.insert(QStringLiteral("server_url"), m_serverUrl);
    root.insert(QStringLiteral("config"), config.object());
    if (!m_mappingStateJson.trimmed().isEmpty()) {
        QJsonParseError mappingError{};
        const QJsonDocument mappingState = QJsonDocument::fromJson(m_mappingStateJson.toUtf8(), &mappingError);
        if (mappingError.error != QJsonParseError::NoError || !mappingState.isObject()) {
            setError(QStringLiteral("映射编辑状态无效，无法保存"));
            return false;
        }
        root.insert(QStringLiteral("mapping_state"), mappingState.object());
    }
    if (!m_turnStateJson.trimmed().isEmpty()) {
        QJsonParseError turnError{};
        const QJsonDocument turnState = QJsonDocument::fromJson(m_turnStateJson.toUtf8(), &turnError);
        if (turnError.error != QJsonParseError::NoError || !turnState.isObject()) {
            setError(QStringLiteral("TURN 编辑状态无效，无法保存"));
            return false;
        }
        root.insert(QStringLiteral("turn_state"), turnState.object());
    }
    return writeConfigFile(root);
}

bool HolePlugin::writeConfigFile(const QJsonObject& root) {
    QSaveFile file(configPath());
    if (!file.open(QIODevice::WriteOnly) || file.write(QJsonDocument(root).toJson(QJsonDocument::Indented)) < 0 || !file.commit()) {
        setError(QStringLiteral("无法保存插件配置"));
        return false;
    }
    return true;
}

bool HolePlugin::readConfigFile(QJsonObject& root) {
    QFile file(configPath());
    if (!file.exists()) return true;
    if (!file.open(QIODevice::ReadOnly)) {
        setError(QStringLiteral("无法读取插件配置"));
        return false;
    }

    QJsonParseError error{};
    const QJsonDocument document = QJsonDocument::fromJson(file.readAll(), &error);
    if (error.error != QJsonParseError::NoError || !document.isObject()) {
        setError(QStringLiteral("插件配置格式无效"));
        return false;
    }
    root = document.object();
    if (!root.value(QStringLiteral("server_url")).isString() || !root.value(QStringLiteral("config")).isObject()) {
        setError(QStringLiteral("插件配置缺少必要字段"));
        return false;
    }
    return true;
}

bool HolePlugin::loadConfig() {
    QJsonObject root;
    if (!readConfigFile(root)) return false;
    if (root.isEmpty()) return true;
    m_serverUrl = root.value(QStringLiteral("server_url")).toString();
    m_backgroundEnabled = root.value(QStringLiteral("background_enabled")).toBool();
    QJsonObject runtimeConfig = root.value(QStringLiteral("config")).toObject();
    QJsonObject transport = runtimeConfig.value(QStringLiteral("transport")).toObject();
    const bool hasPreferred = transport.contains(QStringLiteral("preferred"));
    if (hasPreferred) {
        transport.remove(QStringLiteral("preferred"));
        runtimeConfig.insert(QStringLiteral("transport"), transport);
    }
    m_configJson = QString::fromUtf8(QJsonDocument(runtimeConfig).toJson(QJsonDocument::Compact));
    const QJsonValue mappingState = root.value(QStringLiteral("mapping_state"));
    m_mappingStateJson = mappingState.isObject()
        ? QString::fromUtf8(QJsonDocument(mappingState.toObject()).toJson(QJsonDocument::Compact))
        : QString();
    const QJsonValue turnState = root.value(QStringLiteral("turn_state"));
    m_turnStateJson = turnState.isObject()
        ? QString::fromUtf8(QJsonDocument(turnState.toObject()).toJson(QJsonDocument::Compact))
        : QString();
    emit configChanged();
    if (hasPreferred) return saveConfig();
    return true;
}

QJsonObject HolePlugin::requestObject() const {
    QJsonParseError error{};
    const QJsonDocument config = QJsonDocument::fromJson(m_configJson.toUtf8(), &error);
    if (error.error != QJsonParseError::NoError || !config.isObject()) return {};

    QJsonObject request;
    request.insert(QStringLiteral("api_version"), 1);
    request.insert(QStringLiteral("server_url"), m_serverUrl);
    request.insert(QStringLiteral("config"), config.object());
    return request;
}

QIODevice* HolePlugin::channel() const {
    if (m_socket) return m_socket;
    return m_process && m_process->state() != QProcess::NotRunning ? m_process : nullptr;
}

bool HolePlugin::setBackgroundEnabled(bool enabled) {
    if (m_backgroundEnabled == enabled) return true;
    if (m_state == QStringLiteral("detached")) {
        setError(QStringLiteral("请先重新接管后台核心并停止连接"));
        return false;
    }
    if (m_running || m_reloading || m_connectTimer.isActive() || !m_pendingMethod.isEmpty()
        || m_state == QStringLiteral("attaching") || m_state == QStringLiteral("stopping")
        || m_state == QStringLiteral("starting")) {
        setError(QStringLiteral("请先停止连接再切换后台运行"));
        return false;
    }
    // If the page has not restored the background session yet, check before
    // giving up its address. Only ECONNREFUSED confirms there is no listener.
    if (!enabled && !channel() && tryAttachBackground()) {
        if (m_socket) setError(QStringLiteral("正在确认后台核心状态，请稍后重试"));
        return false;
    }
    // An idle core may already be serving diagnostics. Do not save a mode
    // that disagrees with its transport if it cannot be replaced.
    if (channel() && !canReloadCore()) return false;
    // The form may hold an unsaved draft. Change only the persisted preference.
    QJsonObject root;
    if (!readConfigFile(root)) return false;
    if (root.isEmpty()) {
        root.insert(QStringLiteral("server_url"), QStringLiteral(""));
        root.insert(QStringLiteral("config"), QJsonObject{});
    }
    root.insert(QStringLiteral("background_enabled"), enabled);
    if (!writeConfigFile(root)) return false;
    m_backgroundEnabled = enabled;
    emit configChanged();
    if (channel()) reloadCore();
    return true;
}

QByteArray HolePlugin::backgroundId() const {
    const auto path = QFile::encodeName(QDir(m_pluginDirectory).canonicalPath());
    return QCryptographicHash::hash(path, QCryptographicHash::Sha256).toHex().left(16);
}

void HolePlugin::restoreBackground() {
    if (!m_backgroundEnabled || m_pluginDirectory.isEmpty() || channel() || m_connectTimer.isActive() || m_reloading) return;
    // Opening the page may reattach, but must never start a connection.
    if (!tryAttachBackground() && (m_state == QStringLiteral("attaching") || m_state == QStringLiteral("detached"))) {
        // ECONNREFUSED confirms that the previous listener is gone.
        m_reloadTimer.stop();
        m_reloadAfterAttach = false;
        setError({});
        setState(QStringLiteral("stopped"));
    }
}

// Qt 5 has no abstract-namespace connectToServer. Adopt the connected Unix
// descriptor only after verifying its peer, before sending any configuration.
bool HolePlugin::tryAttachBackground() {
    const QByteArray name = "hole-core-" + QByteArray::number(geteuid()) + "-" + backgroundId();
    sockaddr_un address{};
    address.sun_family = AF_UNIX;
    std::memcpy(address.sun_path + 1, name.constData(), name.size());
    const int fd = ::socket(AF_UNIX, SOCK_STREAM | SOCK_NONBLOCK | SOCK_CLOEXEC, 0);
    auto closeFd = qScopeGuard([fd] { if (fd >= 0) ::close(fd); });
    if (fd < 0 || ::connect(fd, reinterpret_cast<sockaddr*>(&address), offsetof(sockaddr_un, sun_path) + 1 + name.size()) != 0) {
        if (fd >= 0 && errno == ECONNREFUSED) return false; // No listener. Launch is safe.
        failReload(QStringLiteral("无法连接后台核心"), true);
        return true;
    }
    ucred peer{};
    socklen_t length = sizeof(peer);
    if (::getsockopt(fd, SOL_SOCKET, SO_PEERCRED, &peer, &length) != 0 || peer.uid != geteuid()) {
        failReload(QStringLiteral("无法验证后台核心所属用户"), true);
        return true;
    }
    auto socket = new QLocalSocket(this);
    if (!socket->setSocketDescriptor(fd)) {
        delete socket;
        failReload(QStringLiteral("无法接管后台核心"), true);
        return true;
    }
    closeFd.dismiss();
    const bool existing = !m_connectTimer.isActive() && !m_reloading;
    m_connectTimer.stop();
    m_socket = socket;
    connect(socket, &QLocalSocket::readyRead, this, &HolePlugin::readStandardOutput);
    connect(socket, &QLocalSocket::disconnected, this, &HolePlugin::onBackgroundDisconnected);
    if (existing) {
        setState(QStringLiteral("attaching"));
        setError({});
    }
    if (!m_reloadTimer.isActive()) m_reloadTimer.start(10000);
    onProcessStarted();
    return true;
}

void HolePlugin::onBackgroundDisconnected() {
    closeBackgroundSocket();
    if (m_reloadStopping) {
        // shutdown closes the listener before closing this socket. If it is
        // still there, repeat shutdown within the original reload deadline.
        if (!tryAttachBackground()) onProcessFinished(0, QProcess::NormalExit);
        return;
    }
    if (m_reloading) {
        failReload(QStringLiteral("新核心在握手完成前断开，请重新接管"), true);
        return;
    }
    // A dropped control stream does not terminate a running engine. Never
    // launch a second one or replay a pending start while recovering it.
    setState(QStringLiteral("attaching"));
    if (m_running) { m_running = false; emit runningChanged(); }
    clearProcessState();
    if (!m_reloadTimer.isActive()) m_reloadTimer.start(10000);
    QTimer::singleShot(75, this, [this] {
        if (m_state == QStringLiteral("attaching")) restoreBackground();
    });
}

void HolePlugin::closeBackgroundSocket() {
    if (!m_socket) return;
    disconnect(m_socket, nullptr, this, nullptr);
    m_socket->abort();
    m_socket->deleteLater();
    m_socket = nullptr;
}

void HolePlugin::ensureProcess() {
    if (m_reloadStopping || channel() || m_connectTimer.isActive()) return;
    if (m_pluginDirectory.isEmpty()) {
        setError(QStringLiteral("无法确定插件目录"));
        return;
    }

    if (m_process) {
        disconnect(m_process, nullptr, this, nullptr);
        m_process->deleteLater();
        m_process = nullptr;
    }
    if (m_backgroundEnabled && tryAttachBackground()) return;
    auto env = QProcessEnvironment::systemEnvironment();
    env.insert(QStringLiteral("HOLE_NAT_CACHE_DIR"), QDir(m_pluginDirectory).filePath(QStringLiteral(".state")));
    const QString program = QDir(m_pluginDirectory).filePath(QStringLiteral("hole-core"));
    if (m_backgroundEnabled) {
        QProcess launcher;
        launcher.setProcessEnvironment(env);
        launcher.setProgram(program);
        launcher.setArguments({QStringLiteral("--background"), QString::fromLatin1(backgroundId())});
        launcher.setWorkingDirectory(m_pluginDirectory);
        launcher.setStandardInputFile(QProcess::nullDevice());
        launcher.setStandardOutputFile(QProcess::nullDevice());
        launcher.setStandardErrorFile(QProcess::nullDevice());
        if (!launcher.startDetached()) {
            failReload(QStringLiteral("无法启动后台核心，请检查文件和执行权限"));
            return;
        }
        m_connectTimer.start();
        m_reloadTimer.start(10000);
        return;
    }
    m_process = new QProcess(this);
    m_process->setProcessEnvironment(env);
    m_process->setProgram(program);
    m_process->setWorkingDirectory(m_pluginDirectory);
    m_process->setProcessChannelMode(QProcess::SeparateChannels);
    connect(m_process, &QProcess::started, this, &HolePlugin::onProcessStarted);
    connect(m_process, &QProcess::readyReadStandardOutput, this, &HolePlugin::readStandardOutput);
    connect(m_process, &QProcess::readyReadStandardError, this, &HolePlugin::readStandardError);
    connect(m_process, qOverload<int, QProcess::ExitStatus>(&QProcess::finished), this, &HolePlugin::onProcessFinished);
    connect(m_process, &QProcess::errorOccurred, this, [this](QProcess::ProcessError error) {
        if (error != QProcess::FailedToStart) return;
        failReload(QStringLiteral("无法启动 Hole 核心程序，请检查文件和执行权限"));
    });
    m_helloReceived = false;
    m_outputBuffer.clear();
    m_process->start();
}

void HolePlugin::onProcessStarted() {
    if (m_reloadStopping) sendRequest(QStringLiteral("shutdown"));
    else sendHello();
}

void HolePlugin::sendHello() {
    sendRequest(QStringLiteral("hello"));
}

void HolePlugin::sendPendingRequests() {
    if (!m_pendingMethod.isEmpty()) sendStart(m_pendingMethod);
    if (m_probePending) {
        m_probePending = false;
        sendRequest(QStringLiteral("start_nat_probe"), m_probeOptions);
    }
}

void HolePlugin::sendStart(const QString& method) {
    const QJsonObject request = requestObject();
    if (request.isEmpty()) {
        setError(QStringLiteral("配置 JSON 无效"));
        return;
    }
    sendRequest(method, request);
}

QString HolePlugin::sendRequest(const QString& method, const QJsonObject& params) {
    if (m_reloading && method != QStringLiteral("hello") && method != QStringLiteral("shutdown")) return {};
    QIODevice* device = channel();
    if (!device) return {};
    QJsonObject request;
    const QString id = QStringLiteral("p%1").arg(++m_requestId);
    if (method == QStringLiteral("start") || method == QStringLiteral("apply_config")) m_pendingRequestId = id;
    if (method == QStringLiteral("start") || method == QStringLiteral("apply_config") || method == QStringLiteral("stop")) {
        m_stateRequestId = m_requestId;
    }
    request.insert(QStringLiteral("jsonrpc"), QStringLiteral("2.0"));
    request.insert(QStringLiteral("id"), id);
    request.insert(QStringLiteral("method"), method);
    if (!params.isEmpty()) request.insert(QStringLiteral("params"), params);
    device->write(QJsonDocument(request).toJson(QJsonDocument::Compact) + '\n');
    if (m_socket) m_socket->flush();
    return id;
}

void HolePlugin::start() {
    if (m_state == QStringLiteral("detached")) { restoreBackground(); return; }
    if (m_running || m_reloading || m_state == QStringLiteral("attaching")) return;
    if (!saveConfig()) return;
    m_pendingMethod = QStringLiteral("start");
    setState(QStringLiteral("starting"));
    ensureProcess();
    if (m_helloReceived) {
        sendStart(m_pendingMethod);
    }
}

void HolePlugin::stop() {
    if (m_state == QStringLiteral("detached") || m_state == QStringLiteral("attaching")) return;
    if (m_reloading) {
        m_resumeAfterReload = false;
        m_pendingMethod.clear();
        if (m_running) { m_running = false; emit runningChanged(); }
        return;
    }
    m_pendingMethod.clear();
    if (!channel()) {
        setState(QStringLiteral("stopped"));
        return;
    }
    setState(QStringLiteral("stopping"));
    sendRequest(QStringLiteral("stop"));
    refresh();
}

bool HolePlugin::applyConfig() {
    if (!saveConfig()) return false;
    if (m_state == QStringLiteral("detached") || m_state == QStringLiteral("attaching")) return false;
    if (m_reloading) return true; // The new hello will use the latest config.
    if (!channel() && !m_connectTimer.isActive()) {
        start();
        return true;
    }

    // A config edit can land while the initial start is waiting for the
    // bridge hello. Keep the start request pending; sendStart() will use the
    // newest in-memory config once hello arrives. If start was already sent,
    // queue the reconfiguration as a separate request without replacing its
    // pending response tracking.
    if (m_pendingMethod == QStringLiteral("start")) {
        if (m_helloReceived) sendStart(QStringLiteral("apply_config"));
        return true;
    }

    m_pendingMethod = QStringLiteral("apply_config");
    if (m_helloReceived) sendStart(m_pendingMethod);
    return true;
}

void HolePlugin::refresh() {
    if (m_reloading) return;
    if (m_state == QStringLiteral("detached")) { restoreBackground(); return; }
    // Attachment owns one outstanding snapshot until it has reliable state.
    if (m_state == QStringLiteral("attaching")) return;
    if (!channel()) {
        ensureProcess();
        return;
    }
    sendRequest(QStringLiteral("snapshot"));
}

void HolePlugin::networkChanged() {
    sendRequest(QStringLiteral("network_changed"));
}

void HolePlugin::renominateTransports() {
    sendRequest(QStringLiteral("renominate_transports"));
}

void HolePlugin::startNATProbe(const QString& optionsJson) {
    if (m_reloading || m_state == QStringLiteral("attaching") || m_state == QStringLiteral("detached")) return;
    QJsonParseError error{};
    const auto document = QJsonDocument::fromJson(optionsJson.toUtf8(), &error);
    if (optionsJson.size() > 16384 || error.error != QJsonParseError::NoError || !document.isObject()) {
        setError(QStringLiteral("NAT 检测参数无效"));
        return;
    }
    setError({});
    m_probeOptions = document.object();
    m_probePending = true;
    ensureProcess();
    if (m_helloReceived) {
        m_probePending = false;
        sendRequest(QStringLiteral("start_nat_probe"), m_probeOptions);
    }
}

void HolePlugin::cancelNATProbe() {
    m_probePending = false;
    if (m_helloReceived) sendRequest(QStringLiteral("cancel_nat_probe"));
}

QString HolePlugin::requestNATPunchProcess(const QString& transportId, const QString& afterSequence,
                                         const QString& generation, const QString& stream) {
    if (m_reloading || !natPunchProcessAvailable() || !m_natPunchProcessRequestId.isEmpty()) return {};
    if (transportId.isEmpty() || transportId.size() > 256 || afterSequence.size() > 20 || generation.size() > 20) return {};
    QJsonObject params;
    params.insert(QStringLiteral("transport_id"), transportId);
    params.insert(QStringLiteral("after_sequence"), afterSequence);
    params.insert(QStringLiteral("generation"), generation);
    params.insert(QStringLiteral("stream"), stream);
    params.insert(QStringLiteral("limit"), 256);
    m_natPunchProcessRequestId = sendRequest(QStringLiteral("nat_punch_process"), params);
    if (!m_natPunchProcessRequestId.isEmpty()) {
        m_natPunchProcessRequests.append(m_natPunchProcessRequestId);
        while (m_natPunchProcessRequests.size() > 8) m_natPunchProcessRequests.removeFirst();
        m_natPunchProcessTimer.start();
    }
    return m_natPunchProcessRequestId;
}

QString HolePlugin::exportNATPunchProcess(const QString& transportId) {
    if (m_reloading || !natPunchProcessExportAvailable() || !m_natPunchExportRequestId.isEmpty()) return {};
    if (transportId.trimmed().isEmpty() || transportId.size() > 256 || m_pluginDirectory.isEmpty()) return {};
    const QJsonObject params{
        {QStringLiteral("transport_id"), transportId},
        {QStringLiteral("directory"), QDir(m_pluginDirectory).filePath(QStringLiteral("exports"))}
    };
    m_natPunchExportRequestId = sendRequest(QStringLiteral("export_nat_punch_process"), params);
    if (!m_natPunchExportRequestId.isEmpty()) {
        m_natPunchExportRequests.append(m_natPunchExportRequestId);
        while (m_natPunchExportRequests.size() > 8) m_natPunchExportRequests.removeFirst();
        m_natPunchExportTimer.start();
    }
    return m_natPunchExportRequestId;
}

void HolePlugin::clearError() {
    setError({});
}

void HolePlugin::readStandardOutput() {
    m_outputBuffer.append(m_socket ? m_socket->readAll() : m_process->readAllStandardOutput());
    while (true) {
        const qsizetype newline = m_outputBuffer.indexOf('\n');
        if (newline < 0) break;
        const QByteArray line = m_outputBuffer.left(newline).trimmed();
        m_outputBuffer.remove(0, newline + 1);
        if (!line.isEmpty()) handleLine(line);
    }
}

void HolePlugin::readStandardError() {
    if (m_process) m_process->readAllStandardError();
}

void HolePlugin::handleLine(const QByteArray& line) {
    if (m_reloadStopping) return; // Discard the retiring process's late replies.
    QJsonParseError error{};
    const QJsonDocument document = QJsonDocument::fromJson(line, &error);
    if (error.error != QJsonParseError::NoError || !document.isObject()) return;
    const QJsonObject object = document.object();
    const bool attaching = m_state == QStringLiteral("attaching");

    if (object.value(QStringLiteral("method")).toString() == QStringLiteral("event")) {
        if (m_reloading) return; // Wait for the replacement core's hello first.
        const QJsonObject event = object.value(QStringLiteral("params")).toObject();
        const QString kind = event.value(QStringLiteral("kind")).toString();
        const QString state = event.value(QStringLiteral("state")).toString();
        if (attaching && (kind == QStringLiteral("engine") || kind == QStringLiteral("config"))) {
            // Only the snapshot tells us whether this engine still owns a run.
            m_stateRequestId = m_requestId;
            return;
        }
        if (kind == QStringLiteral("engine") && !state.isEmpty()) {
            m_stateRequestId = m_requestId;
            setState(state);
            const bool active = state == QStringLiteral("starting") || state == QStringLiteral("running")
                || state == QStringLiteral("recovering") || state == QStringLiteral("reconfiguring");
            if (m_running != active) {
                m_running = active;
                emit runningChanged();
            }
            if (event.contains(QStringLiteral("error"))) {
                const QJsonObject fault = event.value(QStringLiteral("error")).toObject();
                setError(fault.value(QStringLiteral("message")).toString(QStringLiteral("核心连接失败")));
            } else if (state == QStringLiteral("running") && m_mappingFailureEvent.isEmpty()) {
                // A later successful engine event supersedes a stale error
                // from an earlier reconnect attempt.
                setError({});
            }
        }
        if (kind == QStringLiteral("config") && state == QStringLiteral("applying")) {
            // Completion may reuse the current signal/QUIC connection. A
            // subsequent snapshot determines readiness even if events drop.
            m_stateRequestId = m_requestId;
            setState(QStringLiteral("reconfiguring"));
        }
        if (kind == QStringLiteral("session") || kind == QStringLiteral("listener") || kind == QStringLiteral("mapping")) {
            if (!event.value(QStringLiteral("error")).toObject().isEmpty()) {
                m_stateRequestId = m_requestId;
                setMappingError(event);
            } else if ((state == QStringLiteral("active") || state == QStringLiteral("listening") || state == QStringLiteral("ready"))
                       && kind == m_mappingFailureEvent.value(QStringLiteral("kind")).toString()
                       && event.value(QStringLiteral("mapping_id")) == m_mappingFailureEvent.value(QStringLiteral("mapping_id"))) {
                m_stateRequestId = m_requestId;
                setError({});
            }
        }
        emit eventReceived(QString::fromUtf8(line));
        if (kind == QStringLiteral("nat_diagnostic") || kind == QStringLiteral("engine") || kind == QStringLiteral("config")) refresh();
        return;
    }

    const QJsonObject errorObject = object.value(QStringLiteral("error")).toObject();
    const QString responseId = object.value(QStringLiteral("id")).toString();
    if (m_natPunchExportRequests.contains(responseId)) {
        m_natPunchExportRequests.removeOne(responseId);
        if (responseId != m_natPunchExportRequestId) return;
        m_natPunchExportRequestId.clear();
        m_natPunchExportTimer.stop();
        if (!errorObject.isEmpty()) {
            const QJsonObject data = errorObject.value(QStringLiteral("data")).toObject();
            emit natPunchProcessExportFailed(responseId, data.value(QStringLiteral("message")).toString(QStringLiteral("打洞过程导出失败")));
        } else {
            const QString path = object.value(QStringLiteral("result")).toObject().value(QStringLiteral("path")).toString();
            if (path.isEmpty()) emit natPunchProcessExportFailed(responseId, QStringLiteral("核心未返回导出文件位置"));
            else emit natPunchProcessExportReady(responseId, path);
        }
        return;
    }
    if (m_natPunchProcessRequests.contains(responseId)) {
        m_natPunchProcessRequests.removeOne(responseId);
        if (responseId != m_natPunchProcessRequestId) return;
        m_natPunchProcessRequestId.clear();
        m_natPunchProcessTimer.stop();
        if (!errorObject.isEmpty()) {
            const QJsonObject data = errorObject.value(QStringLiteral("data")).toObject();
            emit natPunchProcessFailed(responseId, data.value(QStringLiteral("message")).toString(QStringLiteral("过程记录读取失败")));
        } else {
            const QJsonObject result = object.value(QStringLiteral("result")).toObject();
            emit natPunchProcessReady(responseId, QString::fromUtf8(QJsonDocument(result).toJson(QJsonDocument::Compact)));
        }
        return;
    }
    if (!errorObject.isEmpty()) {
        const QJsonObject data = errorObject.value(QStringLiteral("data")).toObject();
        if (attaching) {
            failReload(data.value(QStringLiteral("message")).toString(QStringLiteral("接管后台核心失败")), true);
            return;
        }
        if (m_reloading) {
            failReload(data.value(QStringLiteral("message")).toString(QStringLiteral("新核心握手失败")));
            if (m_process) m_process->kill();
            return;
        }
        setError(data.value(QStringLiteral("message")).toString(QStringLiteral("核心请求失败")));
        if (object.value(QStringLiteral("id")).toString() == m_pendingRequestId) {
            emit configApplyFailed(m_lastError);
            m_pendingMethod.clear();
            m_pendingRequestId.clear();
            if (!m_running) setState(QStringLiteral("error"));
            refresh();
        }
        return;
    }

    const QJsonObject result = object.value(QStringLiteral("result")).toObject();
    if (result.contains(QStringLiteral("bridge_version"))) {
        // The hello response is not the start response. Keep the pending
        // operation alive until its own reply arrives; otherwise the first
        // start request is lost and the UI gets a false running state.
        m_helloReceived = true;
        if (!attaching) m_reloadTimer.stop();
        m_natPunchProcessAvailable = result.value(QStringLiteral("methods")).toArray().contains(QJsonValue(QStringLiteral("nat_punch_process")));
        m_natPunchProcessExportAvailable = result.value(QStringLiteral("methods")).toArray().contains(QJsonValue(QStringLiteral("export_nat_punch_process")));
        if (attaching) {
            sendRequest(QStringLiteral("snapshot"));
            return;
        }
        emit capabilitiesChanged();
        if (m_reloading) {
            m_reloading = false;
            const bool resume = m_resumeAfterReload;
            m_resumeAfterReload = false;
            // A new start failure must not inherit the old process's running flag.
            if (m_running) { m_running = false; emit runningChanged(); }
            setState(resume ? QStringLiteral("starting") : QStringLiteral("stopped"));
        }
        sendPendingRequests();
        refresh();
        return;
    }

    const QString method = m_pendingMethod;
    if ((method == QStringLiteral("start") || method == QStringLiteral("apply_config")) && object.value(QStringLiteral("id")).toString() == m_pendingRequestId) {
        if (method == QStringLiteral("start") && !m_running) {
            m_running = true;
            emit runningChanged();
        }
        m_pendingMethod.clear();
        m_pendingRequestId.clear();
        refresh();
    }
    if (result.contains(QStringLiteral("snapshot"))) {
        // Ignore snapshots requested before a command or newer state event;
        // their replies can still be queued in the bridge output.
        const quint64 requestId = object.value(QStringLiteral("id")).toString().mid(1).toULongLong();
        if (requestId <= m_stateRequestId) {
            if (attaching) sendRequest(QStringLiteral("snapshot"));
            return;
        }
        const QJsonObject snapshot = result.value(QStringLiteral("snapshot")).toObject();
        const QString state = snapshot.value(QStringLiteral("engine_state")).toString();
        if (attaching) {
            if (!m_helloReceived || state.isEmpty() || !snapshot.value(QStringLiteral("run_requested")).isBool()) {
                failReload(QStringLiteral("后台核心状态无效，请重新接管"), true);
                return;
            }
            m_reloadTimer.stop();
        }
        m_stateRequestId = requestId;
        if (!state.isEmpty()) setState(state);
        if (snapshot.contains(QStringLiteral("run_requested"))) {
            const bool active = snapshot.value(QStringLiteral("run_requested")).toBool();
            if (m_running != active) {
                m_running = active;
                emit runningChanged();
            }
        }
        const QJsonObject fault = snapshot.value(QStringLiteral("error")).toObject();
        if (!fault.isEmpty()) setError(fault.value(QStringLiteral("message")).toString());
        else updateMappingError(snapshot);
        m_snapshotJson = QString::fromUtf8(QJsonDocument(snapshot).toJson(QJsonDocument::Compact));
        emit snapshotChanged();
        if (attaching) {
            emit capabilitiesChanged();
            if (m_reloadAfterAttach) {
                m_reloadAfterAttach = false;
                reloadCore();
                return;
            }
            if (m_pendingMethod == QStringLiteral("start")) {
                if (m_running) m_pendingMethod.clear();
                else setState(QStringLiteral("starting"));
            }
            sendPendingRequests();
        }
    }
}

void HolePlugin::clearProcessState() {
    m_mappingFailureEvent = {};
    m_helloReceived = false;
    m_natPunchProcessAvailable = false;
    m_natPunchProcessExportAvailable = false;
    m_natPunchProcessTimer.stop();
    const QString processRequest = m_natPunchProcessRequestId;
    m_natPunchProcessRequestId.clear();
    m_natPunchProcessRequests.clear();
    if (!processRequest.isEmpty()) emit natPunchProcessFailed(processRequest, QStringLiteral("核心控制连接已断开"));
    m_natPunchExportTimer.stop();
    const QString exportRequest = m_natPunchExportRequestId;
    m_natPunchExportRequestId.clear();
    m_natPunchExportRequests.clear();
    if (!exportRequest.isEmpty()) emit natPunchProcessExportFailed(exportRequest, QStringLiteral("核心控制连接已断开，打洞过程导出未完成"));
    emit capabilitiesChanged();
    m_outputBuffer.clear();
    m_pendingMethod.clear();
    m_pendingRequestId.clear();
    m_stateRequestId = m_requestId;
    m_probePending = false;
    m_probeOptions = {};
    m_snapshotJson.clear();
    emit snapshotChanged();
}

void HolePlugin::failReload(const QString& message, bool detached) {
    const bool unknown = m_backgroundEnabled && (detached || m_socket);
    m_connectTimer.stop();
    closeBackgroundSocket();
    m_reloadTimer.stop();
    m_reloading = m_reloadStopping = m_resumeAfterReload = m_reloadAfterAttach = false;
    if (m_running) {
        m_running = false;
        emit runningChanged();
    }
    setError(message);
    setState(unknown ? QStringLiteral("detached") : QStringLiteral("error"));
    clearProcessState();
}

bool HolePlugin::canReloadCore() {
    if (m_pluginDirectory.isEmpty()) {
        setError(QStringLiteral("无法确定插件目录"));
        return false;
    }
    const QFileInfo core(QDir(m_pluginDirectory).filePath(QStringLiteral("hole-core")));
    if (!core.isFile() || !core.isExecutable()) {
        setError(QStringLiteral("核心文件不存在或没有执行权限，无法重载"));
        return false;
    }
    return true;
}

void HolePlugin::reloadCore() {
    if (m_reloading || m_connectTimer.isActive() || m_state == QStringLiteral("attaching") || !canReloadCore()) return;
    if (m_backgroundEnabled && !channel()) {
        // A lost control connection may still have a live engine to retire.
        m_reloadAfterAttach = true;
        if (tryAttachBackground()) return;
        m_reloadAfterAttach = false;
    }
    m_resumeAfterReload = m_state != QStringLiteral("stopping")
        && (m_running || m_pendingMethod == QStringLiteral("start") || m_pendingMethod == QStringLiteral("apply_config"));
    m_reloading = true;
    m_reloadStopping = channel() != nullptr;
    setError({});
    setState(QStringLiteral("reloading"));
    clearProcessState();
    if (m_reloadStopping) {
        m_reloadTimer.start(m_socket ? 10000 : 2000);
        if (m_socket || m_process->state() == QProcess::Running) sendRequest(QStringLiteral("shutdown"));
    } else {
        m_pendingMethod = m_resumeAfterReload ? QStringLiteral("start") : QString();
        m_reloadTimer.start(10000);
        ensureProcess();
    }
}

void HolePlugin::onProcessFinished(int, QProcess::ExitStatus) {
    m_reloadTimer.stop();
    clearProcessState();
    if (m_reloadStopping) {
        m_reloadStopping = false;
        m_pendingMethod = m_resumeAfterReload ? QStringLiteral("start") : QString();
        m_reloadTimer.start(10000);
        ensureProcess();
        return;
    }
    if (m_reloading) {
        failReload(QStringLiteral("新核心在握手完成前退出，请检查核心文件后重试"));
        return;
    }
    if (m_running) {
        m_running = false;
        emit runningChanged();
    }
    if (m_state != QStringLiteral("error")) setState(QStringLiteral("stopped"));
}
