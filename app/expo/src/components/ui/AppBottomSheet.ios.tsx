import React from 'react';
import {
  KeyboardAvoidingView,
  ScrollView,
  StyleSheet,
  useWindowDimensions,
  View,
} from 'react-native';
import { RNHostView } from '@expo/ui/swift-ui';
import { useSafeAreaInsets } from 'react-native-safe-area-context';

import { iosColors } from '@/theme/iosDesignTokens';
import type { AppBottomSheetProps as SharedAppBottomSheetProps } from './AppBottomSheet.types';
import { IosBottomSheet } from './IosBottomSheet';

export type AppBottomSheetProps = Omit<SharedAppBottomSheetProps, 'onDidDismiss'>;

/**
 * Native iOS bottom sheet bridge for shared React Native content.
 *
 * Delegates presentation, drag-to-dismiss, drag indicator, detents, and safe-area
 * chrome to SwiftUI's native `BottomSheet` via `IosBottomSheet` + `RNHostView`.
 */
export function AppBottomSheet({
  visible,
  onDismiss,
  children,
  containerColor,
  fullScreen = false,
}: AppBottomSheetProps) {
  const { width } = useWindowDimensions();
  const insets = useSafeAreaInsets();
  const sheetBg = containerColor ?? iosColors?.systemGroupedBackground ?? '#F2F2F7';

  return (
    <IosBottomSheet
      standalone
      visible={visible}
      onDismiss={onDismiss}
      detents={fullScreen ? ['large'] : ['medium', 'large']}
      backgroundColor={sheetBg}
    >
      <RNHostView>
        <KeyboardAvoidingView style={[styles.container, { maxWidth: width }]} behavior="padding">
          <ScrollView
            bounces={false}
            keyboardShouldPersistTaps="handled"
            contentContainerStyle={[
              styles.content,
              { paddingBottom: Math.max(insets.bottom, 20) },
            ]}
          >
            <View>{children}</View>
          </ScrollView>
        </KeyboardAvoidingView>
      </RNHostView>
    </IosBottomSheet>
  );
}

const styles = StyleSheet.create({
  container: {
    flex: 1,
    width: '100%',
  },
  content: {
    paddingHorizontal: 16,
    paddingTop: 20,
  },
});
