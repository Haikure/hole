#include "HolePlugin.h"

#include <QJsonDocument>
#include <QJsonArray>
#include <QFile>
#include <QDir>
#include <QElapsedTimer>
#include <QLocalSocket>
#include <QScopeGuard>
#include <QSignalSpy>
#include <QTemporaryDir>
#include <QtTest>
#include <memory>
#include <sys/socket.h>

// The bridge tests do not attach a host QML engine. Keep dladdr's entry point
// inside this test executable so configuration lookup stays in the test cache.
extern "C" void init_plugin() {}

class HolePluginTest : public QObject {
    Q_OBJECT
    std::unique_ptr<HolePlugin> plugin;

    void coreEvent(const QString& kind, const QString& state) {
        plugin->handleLine(QJsonDocument(QJsonObject{
            {"method", "event"}, {"params", QJsonObject{{"kind", kind}, {"state", state}}}
        }).toJson(QJsonDocument::Compact));
    }

    void snapshot(quint64 id, const QString& state, bool requested) {
        plugin->handleLine(QJsonDocument(QJsonObject{
            {"id", QStringLiteral("p%1").arg(id)},
            {"result", QJsonObject{{"snapshot", QJsonObject{
                {"engine_state", state}, {"run_requested", requested}
            }}}}
        }).toJson(QJsonDocument::Compact));
    }

    void mappingSnapshot(const QJsonArray& mappings, quint64 id = 0) {
        if (!id) { plugin->refresh(); id = plugin->m_requestId; }
        plugin->handleLine(QJsonDocument(QJsonObject{
            {"id", QStringLiteral("p%1").arg(id)},
            {"result", QJsonObject{{"snapshot", QJsonObject{
                {"engine_state", "running"}, {"run_requested", true}, {"mappings", mappings}
            }}}}
        }).toJson(QJsonDocument::Compact));
    }

    QJsonObject outgoingRequest(const QString& id) {
        QByteArray buffer;
        QElapsedTimer deadline;
        deadline.start();
        while (deadline.elapsed() < 1000) {
            buffer.append(plugin->m_process->readAllStandardOutput());
            int newline;
            while ((newline = buffer.indexOf('\n')) >= 0) {
                const QJsonObject request = QJsonDocument::fromJson(buffer.left(newline)).object();
                buffer.remove(0, newline + 1);
                if (request.value(QStringLiteral("id")).toString() == id) return request;
            }
            plugin->m_process->waitForReadyRead(20);
        }
        return {};
    }

private slots:
    void savedConnectionStrategyIsRemovedWithoutLosingEditorState() {
        const QString path = plugin->configPath();
        const bool existed = QFile::exists(path);
        QByteArray original;
        if (existed) {
            QFile file(path);
            QVERIFY(file.open(QIODevice::ReadOnly));
            original = file.readAll();
        }
        const auto restore = qScopeGuard([&] {
            if (existed) {
                QFile file(path);
                if (file.open(QIODevice::WriteOnly)) file.write(original);
            } else QFile::remove(path);
        });
        for (const QString& mode : {QStringLiteral("auto"), QStringLiteral("ice"), QStringLiteral("legacy")}) {
            QJsonObject config{
                {"room", "saved-room"}, {"password", "saved-password"}, {"token", "saved-token"},
                {"transport", QJsonObject{{"preferred", mode}, {"allow_insecure_signal", true}}},
                {"provide", QJsonArray{QJsonObject{{"id", "ssh"}, {"service", "tcp://127.0.0.1:22"}}}}
            };
            const QJsonObject mapping{{"provide", QJsonArray{QJsonObject{{"mappingId", "draft"}, {"active", false}}}}};
            const QJsonObject turn{{"mode", "manual"}, {"credential", "saved-turn"}};
            QFile file(path);
            QVERIFY(file.open(QIODevice::WriteOnly));
            QVERIFY(file.write(QJsonDocument(QJsonObject{
                {"server_url", "wss://example.invalid/ws"}, {"config", config},
                {"mapping_state", mapping}, {"turn_state", turn}
            }).toJson()) > 0);
            file.close();
            QVERIFY(plugin->loadConfig());
            config["transport"] = QJsonObject{{"allow_insecure_signal", true}};
            QCOMPARE(QJsonDocument::fromJson(plugin->configJson().toUtf8()).object(), config);
            QVERIFY(file.open(QIODevice::ReadOnly));
            const QJsonObject saved = QJsonDocument::fromJson(file.readAll()).object();
            QCOMPARE(saved["config"].toObject(), config);
            QCOMPARE(saved["mapping_state"].toObject(), mapping);
            QCOMPARE(saved["turn_state"].toObject(), turn);
        }
    }

    void init() {
        plugin = std::make_unique<HolePlugin>();
        // Capture outgoing RPCs without starting the network core.
        plugin->m_process = new QProcess();
        plugin->m_process->start(QStringLiteral("/bin/cat"), QStringList{});
        QVERIFY(plugin->m_process->waitForStarted());
        plugin->m_helloReceived = true;
        coreEvent("engine", "running");
    }

    void cleanup() {
        plugin->m_process->kill();
        plugin->m_process->waitForFinished();
        plugin.reset();
    }

    void backgroundCoreLifecycle() {
        const auto corePid = [](HolePlugin& bridge) {
            ucred peer{};
            socklen_t length = sizeof(peer);
            if (!bridge.m_socket || getsockopt(bridge.m_socket->socketDescriptor(), SOL_SOCKET,
                                               SO_PEERCRED, &peer, &length) != 0) return -1;
            return peer.pid;
        };
        const QString childDir = qEnvironmentVariable("HOLE_TEST_PLUGIN_DIR");
        if (!childDir.isEmpty()) {
            HolePlugin host;
            host.m_pluginDirectory = childDir;
            QVERIFY(!host.backgroundEnabled());
            QVERIFY(host.setBackgroundEnabled(true));
            host.setServerUrl("wss://127.0.0.1:1/ws");
            host.setConfigJson(R"({"room":"test","password":"test","token":"test","device_name":"pen","ice":{"stun_urls":[]},"turn":{"mode":"off"}})");
            QVERIFY(!host.requestObject().value("config").toObject().contains("background_enabled"));
            host.start();
            QTRY_VERIFY_WITH_TIMEOUT((host.running() && !host.snapshotJson().isEmpty()) || host.state() == "error", 3000);
            QVERIFY2(host.running(), qPrintable(host.lastError()));
            QVERIFY(corePid(host) > 0);
            QFile ready(childDir + "/ready");
            QVERIFY(ready.open(QIODevice::WriteOnly));
            ready.write(QByteArray::number(corePid(host)));
            ready.close();
            QTest::qWait(10000); // The parent terminates the UI without running destructors.
            host.stop();
            QFAIL("test host was not terminated");
        }

        QTemporaryDir dir;
        QVERIFY(dir.isValid());
        // Let QtTest select the case, including when only logging options were passed.
        QCOMPARE(QProcess::execute("go", {"build", "-C", qEnvironmentVariable("HOLE_TEST_ROOT", QDir::currentPath()),
                                          "-o", dir.filePath("hole-core"), "./cmd/hole-core"}), 0);
        QProcess ui;
        auto env = QProcessEnvironment::systemEnvironment();
        env.insert("HOLE_TEST_PLUGIN_DIR", dir.path());
        ui.setProcessEnvironment(env);
        ui.start(QCoreApplication::applicationFilePath(), {"backgroundCoreLifecycle"});
        QVERIFY(ui.waitForStarted());
        const auto cleanup = qScopeGuard([&] {
            if (ui.state() != QProcess::NotRunning) { ui.kill(); ui.waitForFinished(); }
            QFile(dir.filePath(".disabled")).open(QIODevice::WriteOnly);
            HolePlugin bridge;
            bridge.m_pluginDirectory = dir.path();
            bridge.loadConfig();
            bridge.restoreBackground();
        });
        QFile ready(dir.filePath("ready"));
        QTRY_VERIFY_WITH_TIMEOUT(ready.size() > 0 || ui.state() == QProcess::NotRunning, 5000);
        QVERIFY2(ready.open(QIODevice::ReadOnly), ui.readAllStandardOutput().constData());
        const int pid = ready.readAll().toInt();
        ui.kill();
        QVERIFY(ui.waitForFinished());
        for (int attempt = 0; attempt < 2; ++attempt) {
            HolePlugin bridge;
            bridge.m_pluginDirectory = dir.path();
            QVERIFY(bridge.loadConfig());
            QVERIFY(bridge.backgroundEnabled());
            bridge.restoreBackground();
            QVERIFY(bridge.m_socket);
            // Invalidate the first snapshot between hello and its reply.
            if (attempt == 0) {
                connect(bridge.m_socket, &QLocalSocket::readyRead, &bridge, [&bridge, sentFault = false]() mutable {
                    if (sentFault || !bridge.m_helloReceived) return;
                    sentFault = true;
                    bridge.handleLine(R"({"method":"event","params":{"kind":"session","state":"error","error":{"code":"service_refused"}}})");
                });
            }
            QTRY_VERIFY_WITH_TIMEOUT(bridge.running(), 2000);
            QCOMPARE(corePid(bridge), pid);
            QVERIFY(!bridge.setBackgroundEnabled(false));
            if (attempt == 0) {
                bridge.m_socket->abort();
                QVERIFY(!bridge.setBackgroundEnabled(false));
                QTRY_VERIFY_WITH_TIMEOUT(bridge.running() && !bridge.snapshotJson().isEmpty(), 2000);
                QCOMPARE(corePid(bridge), pid);
                continue; // A normal plugin teardown must also preserve the engine.
            }
            bridge.reloadCore();
            QTRY_VERIFY_WITH_TIMEOUT(!bridge.reloading() && bridge.running(), 3000);
            QVERIFY(corePid(bridge) > 0 && corePid(bridge) != pid);
            bridge.stop();
            QTRY_COMPARE_WITH_TIMEOUT(bridge.state(), QStringLiteral("stopped"), 2000);
            QVERIFY(!bridge.running());
            QVERIFY(QFile::rename(dir.filePath("hole-core"), dir.filePath("core.new")));
            QVERIFY(!bridge.setBackgroundEnabled(false));
            QVERIFY(bridge.backgroundEnabled() && bridge.coreReady());
            QVERIFY(QFile::rename(dir.filePath("core.new"), dir.filePath("hole-core")));
            const auto savedUrl = bridge.serverUrl();
            bridge.setServerUrl({}); // An unsaved edit must not replace the persisted URL.
            QVERIFY(bridge.setBackgroundEnabled(false));
            QTRY_VERIFY_WITH_TIMEOUT(!bridge.reloading() && bridge.coreReady(), 3000);
            QVERIFY(!bridge.m_socket && bridge.m_process);
            QVERIFY(bridge.loadConfig());
            QCOMPARE(bridge.serverUrl(), savedUrl);
            QVERIFY(!bridge.backgroundEnabled());
        }
    }

    void sessionFailurePreservesContextUntilRecovery() {
        plugin->refresh();
        const auto oldSnapshot = plugin->m_requestId;
        const QJsonObject fault{{"code", "service_refused"}, {"message", "目标拒绝连接：connection refused"}};
        const QJsonObject event{{"kind", "session"}, {"state", "error"}, {"mapping_id", "ssh"},
            {"protocol", "tcp"}, {"session_id", "0123456789abcdef"}, {"stage", "dial"},
            {"target", "127.0.0.1:22"}, {"error", fault}};
        plugin->handleLine(QJsonDocument(QJsonObject{{"method", "event"}, {"params", event}}).toJson(QJsonDocument::Compact));
        const QString detailed = plugin->lastError();
        for (const auto& value : {"ssh", "tcp", "0123456789abcdef", "dial", "127.0.0.1:22", "service_refused", "connection refused"})
            QVERIFY2(detailed.contains(QLatin1String(value)), value);
        mappingSnapshot({}, oldSnapshot);
        QCOMPARE(plugin->lastError(), detailed);
        mappingSnapshot(QJsonArray{QJsonObject{{"id", "ssh"}, {"protocol", "tcp"}, {"endpoint", "127.0.0.1:22"}, {"error", fault}}});
        QCOMPARE(plugin->lastError(), detailed); // The snapshot cannot lose event context.
        coreEvent("engine", "running");
        QCOMPARE(plugin->lastError(), detailed);
        mappingSnapshot(QJsonArray{QJsonObject{{"id", "ssh"}, {"protocol", "tcp"}}});
        QVERIFY(plugin->lastError().isEmpty());
        QVERIFY(plugin->running());
    }

    void snapshotRecoversMappingAndListenerErrorsWithoutClearingRPCError() {
        const QJsonObject fault{{"code", "address_in_use"}, {"message", "bind: address already in use"}};
        const QJsonObject listener{{"state", "error"}, {"address", "127.0.0.1:8080"}, {"error", fault}};
        mappingSnapshot(QJsonArray{QJsonObject{{"id", "web"}, {"protocol", "tcp"}, {"listener", listener}}});
        for (const auto& value : {"web", "127.0.0.1:8080", "address_in_use", "address already in use"})
            QVERIFY2(plugin->lastError().contains(QLatin1String(value)), value);
        const QJsonObject recovered{{"kind", "listener"}, {"state", "ready"}, {"mapping_id", "web"}};
        plugin->handleLine(QJsonDocument(QJsonObject{{"method", "event"}, {"params", recovered}}).toJson(QJsonDocument::Compact));
        QVERIFY(plugin->lastError().isEmpty());
        mappingSnapshot(QJsonArray{QJsonObject{{"id", "web"}, {"error", fault}}});
        QVERIFY(plugin->lastError().contains(QStringLiteral("address_in_use")));
        QVERIFY(plugin->lastError().startsWith(QStringLiteral("映射失败")));
        plugin->setError(QStringLiteral("保存配置失败"));
        mappingSnapshot({});
        QCOMPARE(plugin->lastError(), QStringLiteral("保存配置失败"));
    }

    void onlineApplyWithoutRejoin() {
        coreEvent("config", "applying");
        QCOMPARE(plugin->state(), QStringLiteral("reconfiguring"));
        QVERIFY(plugin->running());
        const auto before = plugin->m_requestId;
        coreEvent("config", "applied");
        QVERIFY(plugin->m_requestId > before); // Completion requests a snapshot.
        snapshot(plugin->m_requestId, "running", true);
        QCOMPARE(plugin->state(), QStringLiteral("running"));
        QVERIFY(plugin->running());
    }

    void lostCompletionRecoversFromPoll() {
        coreEvent("config", "applying");
        plugin->refresh();
        snapshot(plugin->m_requestId, "running", true);
        QCOMPARE(plugin->state(), QStringLiteral("running"));
    }

    void completionDoesNotClaimRecoveredConnection() {
        coreEvent("config", "applying");
        coreEvent("engine", "recovering");
        coreEvent("config", "applied");
        snapshot(plugin->m_requestId, "recovering", true);
        QCOMPARE(plugin->state(), QStringLiteral("recovering"));
        QVERIFY(plugin->running());
    }

    void staleSnapshotsDoNotFinishNewApply() {
        plugin->refresh();
        const auto old = plugin->m_requestId;
        plugin->sendRequest("apply_config");
        coreEvent("config", "applying");
        snapshot(old, "running", true);
        QCOMPARE(plugin->state(), QStringLiteral("reconfiguring"));
        QVERIFY(plugin->snapshotJson().isEmpty());
        snapshot(plugin->m_requestId, "reconfiguring", true);
        QCOMPARE(plugin->state(), QStringLiteral("reconfiguring"));
        coreEvent("config", "applied");
        snapshot(plugin->m_requestId, "running", true);
        QCOMPARE(plugin->state(), QStringLiteral("running"));
    }

    void reconfiguringKeepsRunRequested() {
        coreEvent("engine", "reconfiguring");
        QVERIFY(plugin->running());
        snapshot(plugin->m_requestId, "reconfiguring", true);
        QVERIFY(plugin->running());
    }

    void stoppedSnapshotRepairsLostStopEvent() {
        plugin->refresh();
        snapshot(plugin->m_requestId, "stopped", false);
        QCOMPARE(plugin->state(), QStringLiteral("stopped"));
        QVERIFY(!plugin->running());
    }

    void rejectedApplyRefreshesAndReportsFailure() {
        plugin->m_pendingMethod = "apply_config";
        plugin->sendRequest("apply_config");
        const auto request = plugin->m_pendingRequestId;
        QSignalSpy failed(plugin.get(), &HolePlugin::configApplyFailed);
        plugin->handleLine(QJsonDocument(QJsonObject{
            {"id", request}, {"error", QJsonObject{{"data", QJsonObject{{"message", "invalid mapping"}}}}}
        }).toJson(QJsonDocument::Compact));
        QCOMPARE(failed.count(), 1);
        QCOMPARE(failed.at(0).at(0).toString(), QStringLiteral("invalid mapping"));
        QVERIFY(plugin->m_pendingRequestId.isEmpty());
        snapshot(plugin->m_requestId, "running", true);
        QCOMPARE(plugin->lastError(), QStringLiteral("invalid mapping"));
        QCOMPARE(plugin->state(), QStringLiteral("running"));
    }

    void punchExportNegotiatesCapability() {
        QVERIFY(!plugin->natPunchProcessExportAvailable());
        QVERIFY(plugin->exportNATPunchProcess("pair").isEmpty());
        plugin->handleLine(QJsonDocument(QJsonObject{
            {"id", "hello"}, {"result", QJsonObject{{"bridge_version", 1},
                {"methods", QJsonArray{"nat_punch_process", "export_nat_punch_process"}}}}
        }).toJson(QJsonDocument::Compact));
        QVERIFY(plugin->natPunchProcessExportAvailable());
        plugin->handleLine(QJsonDocument(QJsonObject{
            {"id", "old-hello"}, {"result", QJsonObject{{"bridge_version", 1},
                {"methods", QJsonArray{"nat_punch_process"}}}}
        }).toJson(QJsonDocument::Compact));
        QVERIFY(!plugin->natPunchProcessExportAvailable());
    }

    void punchExportDoesNotInterruptProcessReadingOrConnection() {
        QTemporaryDir directory;
        QVERIFY(directory.isValid());
        plugin->m_pluginDirectory = directory.path();
        plugin->m_natPunchProcessAvailable = plugin->m_natPunchProcessExportAvailable = true;
        const QString read = plugin->requestNATPunchProcess("pair", "24", "7", "discovery");
        QVERIFY(!read.isEmpty());
        QSignalSpy ready(plugin.get(), &HolePlugin::natPunchProcessExportReady);
        const QString id = plugin->exportNATPunchProcess("pair");
        QVERIFY(!id.isEmpty());
        QVERIFY(plugin->exportNATPunchProcess("pair").isEmpty());
        const QJsonObject request = outgoingRequest(id);
        QCOMPARE(request.value("method").toString(), QStringLiteral("export_nat_punch_process"));
        const QJsonObject params = request.value("params").toObject();
        QCOMPARE(params.value("transport_id").toString(), QStringLiteral("pair"));
        QCOMPARE(params.value("directory").toString(), QDir(directory.path()).filePath("exports"));
        QCOMPARE(params.size(), 2);
        const QString path = QDir(directory.path()).filePath("exports/hole-nat-punch-record.json");
        plugin->handleLine(QJsonDocument(QJsonObject{
            {"id", id}, {"result", QJsonObject{{"path", path}}}
        }).toJson(QJsonDocument::Compact));
        QCOMPARE(ready.count(), 1);
        QCOMPARE(ready.at(0).at(0).toString(), id);
        QCOMPARE(ready.at(0).at(1).toString(), path);
        QCOMPARE(plugin->m_natPunchProcessRequestId, read);
        QVERIFY(plugin->m_natPunchExportRequestId.isEmpty());
        QVERIFY(!plugin->m_natPunchExportTimer.isActive());
        QCOMPARE(plugin->state(), QStringLiteral("running"));
        QVERIFY(plugin->running());
        QVERIFY(plugin->lastError().isEmpty());
    }

    void punchExportTimeoutDiscardsLateReplyAndAllowsRetry() {
        plugin->m_natPunchProcessExportAvailable = true;
        QSignalSpy ready(plugin.get(), &HolePlugin::natPunchProcessExportReady);
        QSignalSpy failed(plugin.get(), &HolePlugin::natPunchProcessExportFailed);
        const QString first = plugin->exportNATPunchProcess("pair");
        QVERIFY(!first.isEmpty());
        plugin->m_natPunchExportTimer.stop();
        QVERIFY(QMetaObject::invokeMethod(&plugin->m_natPunchExportTimer, "timeout"));
        QCOMPARE(failed.count(), 1);
        QCOMPARE(failed.at(0).at(0).toString(), first);
        const QString second = plugin->exportNATPunchProcess("pair");
        QVERIFY(!second.isEmpty());
        plugin->handleLine(QJsonDocument(QJsonObject{
            {"id", first}, {"result", QJsonObject{{"path", "/tmp/late.json"}}}
        }).toJson(QJsonDocument::Compact));
        QCOMPARE(ready.count(), 0);
        QCOMPARE(plugin->m_natPunchExportRequestId, second);
        plugin->handleLine(QJsonDocument(QJsonObject{
            {"id", second}, {"error", QJsonObject{{"data", QJsonObject{{"message", "storage full"}}}}}
        }).toJson(QJsonDocument::Compact));
        QCOMPARE(failed.count(), 2);
        QCOMPARE(failed.at(1).at(1).toString(), QStringLiteral("storage full"));
        QVERIFY(plugin->m_natPunchExportRequestId.isEmpty());
        QCOMPARE(plugin->state(), QStringLiteral("running"));
        QVERIFY(plugin->lastError().isEmpty());
    }

    void punchExportReportsCoreExitAndMissingFilePath() {
        plugin->m_natPunchProcessExportAvailable = true;
        QSignalSpy failed(plugin.get(), &HolePlugin::natPunchProcessExportFailed);
        const QString id = plugin->exportNATPunchProcess("pair");
        QVERIFY(!id.isEmpty());
        plugin->handleLine(QJsonDocument(QJsonObject{{"id", id}, {"result", QJsonObject{}}}).toJson(QJsonDocument::Compact));
        QCOMPARE(failed.count(), 1);
        QVERIFY(plugin->m_natPunchExportRequestId.isEmpty());
        const QString next = plugin->exportNATPunchProcess("pair");
        QVERIFY(!next.isEmpty());
        plugin->clearProcessState();
        QCOMPARE(failed.count(), 2);
        QCOMPARE(failed.at(1).at(0).toString(), next);
        QVERIFY(!plugin->natPunchProcessExportAvailable());
        QVERIFY(plugin->m_natPunchExportRequests.isEmpty());
        QVERIFY(!plugin->m_natPunchExportTimer.isActive());
    }
};

QTEST_GUILESS_MAIN(HolePluginTest)
#include "tst_HolePlugin.moc"
