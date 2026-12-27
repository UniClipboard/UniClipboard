import { unicEngineNative } from "@/engine/nativeModule";

let nextPresentationID = 0;

export class SendSession {
  constructor(readonly fromSystemShare = false) {}

  readonly presentationID = ++nextPresentationID;
  private nativeID?: Promise<string>;
  private cancelled = false;

  get closed(): boolean {
    return this.cancelled;
  }

  async run<T>(submit: (id: string) => Promise<T>): Promise<T | undefined> {
    if (this.closed) return;
    this.nativeID ??= unicEngineNative.beginSendSession().catch((error) => {
      this.nativeID = undefined;
      throw error;
    });
    try {
      const id = await this.nativeID;
      if (this.closed) return;
      const result = await submit(id);
      if (!this.closed) return result;
    } catch (error) {
      if (!this.closed) throw error;
    }
  }

  async cancel(): Promise<void> {
    if (this.closed) return;
    this.cancelled = true;
    const id = await this.nativeID?.catch(() => undefined);
    if (id) await unicEngineNative.cancelSendSession(id);
  }
}
