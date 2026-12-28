import { create } from 'zustand';
import type { Message, MessageAction, MessageType } from '@/components/MessageToast.types';

export type ShowMessageOptions = Pick<Message, 'action' | 'onTimeout'>;

interface MessageState {
  message: Message | null;
  pending: Message | null;
  showPending: (text: string, action: MessageAction) => () => void;
  showMessage: (text: string, type?: MessageType, options?: ShowMessageOptions) => void;
  clearMessage: () => void;
}

export const useMessageStore = create<MessageState>((set, get) => ({
  message: null,
  pending: null,
  showPending: (text, action) => {
    const pending: Message = { text, type: 'info', action, persistent: true };
    set({ pending });
    return () => {
      if (get().pending === pending) set({ pending: null });
    };
  },
  showMessage: (text: string, type: MessageType = 'info', options?: ShowMessageOptions) => {
    // 新消息顶掉旧消息时,旧消息视为自然结束(撤销类操作需要据此提交)
    get().message?.onTimeout?.();
    set({ message: { text, type, ...options } });
  },
  clearMessage: () => {
    set({ message: null });
  },
}));
