/**
 * Platform policy for SendSheet dismissal while a transfer is active.
 * On iOS/default, closing the sheet cancels the active SendSession.
 * On Android (see `sendSheetClosePolicy.android.ts`), closing the sheet hands
 * off active transfers to the Home FAB progress indicator instead of cancelling.
 */
export const HANDS_OFF_TRANSFER_ON_CLOSE = false;
