package app.uniclipboard.engine;

interface IEngineUi {
    boolean hasWindowFocus();
    oneway void event(String value);
    oneway void resync(String reason);
    oneway void backgroundChanged(String reason);
    oneway void migrationProgress(String stage, long processed, long total);
}
