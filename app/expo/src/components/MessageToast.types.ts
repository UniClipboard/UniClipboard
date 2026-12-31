export type MessageType = 'success' | 'error' | 'info';

/** 消息附带的单个操作(如「撤销」「更新」)。 */
export interface MessageAction {
  label: string;
  onPress: () => void;
}

export interface Message {
  text: string;
  type: MessageType;
  action?: MessageAction;
  /** The action owner dismisses this message when its work finishes. */
  persistent?: boolean;
  /** 消息自然消失(未点操作)时回调——撤销类操作据此提交真正的删除 */
  onTimeout?: () => void;
}

export interface MessageToastProps {
  message: Message | null;
  /** 动画播完(或被打断)后回调,宿主借此清空 message 状态 */
  onMessageShown: () => void;
  bottomOffset?: number;
}
