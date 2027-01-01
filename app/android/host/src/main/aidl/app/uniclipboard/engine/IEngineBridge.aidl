package app.uniclipboard.engine;

import app.uniclipboard.engine.EngineBridgePayload;
import app.uniclipboard.engine.IEngineUi;

interface IEngineBridge {
    void attach(IEngineUi ui, boolean shareSessionActive);
    oneway void detach(IEngineUi ui);
    EngineBridgePayload call(IEngineUi ui, String method, in EngineBridgePayload input);
}
