#pragma once

#include <QJsonObject>
#include <QProcess>
#include <QObject>
#include <QString>
#include <QStringList>
#include <QTimer>

class QQmlEngine;
class QLocalSocket;

class HolePlugin final : public QObject {
    Q_OBJECT
    Q_PROPERTY(QString state READ state NOTIFY stateChanged)
    Q_PROPERTY(bool running READ running NOTIFY runningChanged)
    Q_PROPERTY(bool reloading READ reloading NOTIFY stateChanged)
    Q_PROPERTY(bool backgroundEnabled READ backgroundEnabled NOTIFY configChanged)
    Q_PROPERTY(QString serverUrl READ serverUrl WRITE setServerUrl NOTIFY configChanged)
    Q_PROPERTY(QString configJson READ configJson WRITE setConfigJson NOTIFY configChanged)
    Q_PROPERTY(QString mappingStateJson READ mappingStateJson WRITE setMappingStateJson NOTIFY configChanged)
    Q_PROPERTY(QString turnStateJson READ turnStateJson WRITE setTurnStateJson NOTIFY configChanged)
    Q_PROPERTY(QString lastError READ lastError NOTIFY lastErrorChanged)
    Q_PROPERTY(QString snapshotJson READ snapshotJson NOTIFY snapshotChanged)
    Q_PROPERTY(QString pluginDirectory READ pluginDirectory CONSTANT)
    Q_PROPERTY(bool coreReady READ coreReady NOTIFY capabilitiesChanged)
    Q_PROPERTY(bool natPunchProcessAvailable READ natPunchProcessAvailable NOTIFY capabilitiesChanged)
    Q_PROPERTY(bool natPunchProcessExportAvailable READ natPunchProcessExportAvailable NOTIFY capabilitiesChanged)

public:
    explicit HolePlugin(QObject* parent = nullptr);
    ~HolePlugin() override;

    QString state() const { return m_state; }
    bool running() const { return m_running; }
    bool reloading() const { return m_reloading; }
    bool backgroundEnabled() const { return m_backgroundEnabled; }
    QString serverUrl() const { return m_serverUrl; }
    QString configJson() const { return m_configJson; }
    QString mappingStateJson() const { return m_mappingStateJson; }
    QString turnStateJson() const { return m_turnStateJson; }
    QString lastError() const { return m_lastError; }
    QString snapshotJson() const { return m_snapshotJson; }
    QString pluginDirectory() const { return m_pluginDirectory; }
    bool coreReady() const { return m_helloReceived && m_state != QStringLiteral("attaching"); }
    bool natPunchProcessAvailable() const { return coreReady() && m_natPunchProcessAvailable; }
    bool natPunchProcessExportAvailable() const { return coreReady() && m_natPunchProcessExportAvailable; }

    void setServerUrl(const QString& value);
    void setConfigJson(const QString& value);
    void setMappingStateJson(const QString& value);
    void setTurnStateJson(const QString& value);

    Q_INVOKABLE void start();
    Q_INVOKABLE void stop();
    Q_INVOKABLE bool setBackgroundEnabled(bool enabled);
    Q_INVOKABLE void restoreBackground();
    Q_INVOKABLE void reloadCore();
    Q_INVOKABLE bool applyConfig();
    Q_INVOKABLE void refresh();
    Q_INVOKABLE void networkChanged();
    Q_INVOKABLE void renominateTransports();
    Q_INVOKABLE void startNATProbe(const QString& optionsJson);
    Q_INVOKABLE void cancelNATProbe();
    Q_INVOKABLE QString requestNATPunchProcess(const QString& transportId, const QString& afterSequence,
                                              const QString& generation, const QString& stream);
    Q_INVOKABLE QString exportNATPunchProcess(const QString& transportId);
    Q_INVOKABLE bool saveConfig();
    Q_INVOKABLE bool loadConfig();
    Q_INVOKABLE void clearError();

signals:
    void stateChanged();
    void runningChanged();
    void configChanged();
    void lastErrorChanged();
    void snapshotChanged();
    void eventReceived(const QString& eventJson);
    void configApplyFailed(const QString& message);
    void capabilitiesChanged();
    void natPunchProcessReady(const QString& requestId, const QString& resultJson);
    void natPunchProcessFailed(const QString& requestId, const QString& message);
    void natPunchProcessExportReady(const QString& requestId, const QString& path);
    void natPunchProcessExportFailed(const QString& requestId, const QString& message);

private slots:
    void onProcessStarted();
    void onProcessFinished(int exitCode, QProcess::ExitStatus status);
    void readStandardOutput();
    void readStandardError();

private:
    friend class HolePluginTest;
    bool readConfigFile(QJsonObject& root);
    bool writeConfigFile(const QJsonObject& root);
    QIODevice* channel() const;
    void ensureProcess();
    QByteArray backgroundId() const;
    bool tryAttachBackground();
    void onBackgroundDisconnected();
    void closeBackgroundSocket();
    void clearProcessState();
    bool canReloadCore();
    void failReload(const QString& message, bool detached = false);
    void sendHello();
    void sendPendingRequests();
    void sendStart(const QString& method);
    QString sendRequest(const QString& method, const QJsonObject& params = {});
    void handleLine(const QByteArray& line);
    void setState(const QString& value);
    void setError(const QString& value);
    void setMappingError(QJsonObject event);
    void updateMappingError(const QJsonObject& snapshot);
    QJsonObject requestObject() const;
    QString configPath() const;

    QProcess* m_process = nullptr;
    QLocalSocket* m_socket = nullptr;
    QTimer m_connectTimer;
    bool m_backgroundEnabled = false;
    bool m_reloadAfterAttach = false;
    QTimer m_reloadTimer;
    bool m_reloading = false;
    bool m_reloadStopping = false;
    bool m_resumeAfterReload = false;
    QString m_pluginDirectory;
    QString m_state = QStringLiteral("stopped");
    QString m_serverUrl;
    QString m_configJson = QStringLiteral("{\"room\":\"\",\"password\":\"\",\"token\":\"\",\"device_name\":\"pen\",\"session_timeout\":\"10m\",\"transport\":{},\"provide\":[],\"consume\":[]}");
    QString m_mappingStateJson;
    QString m_turnStateJson;
    QString m_lastError;
    QJsonObject m_mappingFailureEvent;
    QString m_snapshotJson;
    QByteArray m_outputBuffer;
    quint64 m_requestId = 0;
    quint64 m_stateRequestId = 0;
    bool m_running = false;
    bool m_helloReceived = false;
    QString m_pendingMethod;
    QString m_pendingRequestId;
    bool m_probePending = false;
    QJsonObject m_probeOptions;
    bool m_natPunchProcessAvailable = false;
    QString m_natPunchProcessRequestId;
    QStringList m_natPunchProcessRequests;
    QTimer m_natPunchProcessTimer;
    bool m_natPunchProcessExportAvailable = false;
    QString m_natPunchExportRequestId;
    QStringList m_natPunchExportRequests;
    QTimer m_natPunchExportTimer;
};

extern "C" void init_plugin();
extern "C" void attach_engine(QQmlEngine* engine);
extern "C" void destroy_plugin();
