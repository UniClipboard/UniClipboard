import { useIsFocused } from "@react-navigation/native";
import { Platform } from "react-native";
import { FAB_SIZE } from "@/components/AddActionsFab.types";
import { CardContextOverlay } from "@/components/CardContextOverlay";
import { ClipboardDetailModal } from "@/components/ClipboardDetailModal";
import { ConnectedMessageToast } from "@/components/ConnectedMessageToast";
import { ReceiveResultsSheet } from "@/components/ReceiveResultsSheet";
import { WordPickerOverlay } from "@/components/WordPickerOverlay";
import { HistoryTagEditor } from "./HistoryTagEditor";
import type { HomeController } from "./useHomeController";

export function HomeOverlays({ c }: { c: HomeController }) {
  const focused = useIsFocused();
  return (
    <>
      {Platform.OS === "android" && focused && (
        <ConnectedMessageToast bottomOffset={c.insets.bottom + FAB_SIZE + 24} />
      )}
      {c.wordPickerTarget && (
        <WordPickerOverlay
          {...c.wordPickerTarget}
          onSendTo={c.openSendToText}
          onDismiss={() => c.setWordPickerTarget(null)}
        />
      )}
      <ClipboardDetailModal
        visible={c.detailPageItem != null}
        onDismiss={c.closeDetailPage}
        c={c}
        item={c.detailPageItem}
      />
      <ReceiveResultsSheet
        visible={c.receiveResultsOpen}
        onClose={() => c.setReceiveResultsOpen(false)}
        onSelectItem={(item) => {
          c.setReceiveResultsOpen(false);
          c.openDetailPage(item);
        }}
      />
      <HistoryTagEditor item={c.tagEditItem} onClose={c.closeTagEditor} />
      <CardContextOverlay
        item={c.contextItem}
        displayKind={c.contextDisplayKind}
        anchor={c.contextTarget?.anchor ?? null}
        actionGroups={c.actionMenuGroups}
        onDismiss={c.handleContextDismiss}
        onOpenDetail={c.openDetailPage}
      />
    </>
  );
}
