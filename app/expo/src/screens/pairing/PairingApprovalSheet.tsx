import { useState } from 'react';
import { testID } from '@expo/ui/jetpack-compose/modifiers';
import { Box, DropdownMenu, DropdownMenuItem, Text as ComposeText } from '@expo/ui/jetpack-compose';
import { ActivityIndicator, ScrollView, StyleSheet, Text, View } from 'react-native';
import { Check, Laptop } from 'lucide-react-native';
import { useTranslation } from 'react-i18next';

import { AppBottomSheet, AppButton, AppHost } from '@/components/ui';
import type { ApprovalScope } from '@/engine/types';
import { useTheme } from '@/hooks/useTheme';
import { FingerprintVerifyPanel } from './FingerprintVerifyPanel';
import type { PairingApprovalSheetProps } from './PairingApprovalSheet.types';
import {
  approvalDefaultScope,
  approvalDescription,
  approvalPrimaryAction,
  approvalScopeOptions,
  approvalScopeSummary,
  approvalTitle,
  deviceApprovalKey,
  deviceDisplayName,
} from './pairingUtils';

/**
 * Global M3 bottom sheet that pops up automatically whenever a device needs
 * fingerprint confirmation, and transitions cleanly through waiting -> connected.
 */
export function PairingApprovalSheet({
  visible,
  phase,
  device,
  peerName,
  busy,
  errorMessage,
  onApprove,
  onReject,
  onDismiss,
}: PairingApprovalSheetProps) {
  const { t } = useTranslation();
  const { theme } = useTheme();
  const c = theme.colors;
  const pair = (key: string, values?: Record<string, string>) =>
    t(`settingsSync:pairing.${key}`, values);

  const approvalKey = device ? deviceApprovalKey(device) : '';
  const [optionsFor, setOptionsFor] = useState<string | null>(null);
  const [scopeOverride, setScopeOverride] = useState<{
    key: string;
    scope: ApprovalScope;
  } | null>(null);
  const defaultScope = approvalDefaultScope(device);
  const selectedScope =
    scopeOverride && scopeOverride.key === approvalKey ? scopeOverride.scope : defaultScope;
  const scopeOptions = approvalScopeOptions(device);
  const action = approvalPrimaryAction(device, selectedScope);
  const canReject = Boolean(device && (device.trust === 'pending' || device.lan_request_id));
  const displayName = device ? deviceDisplayName(device) : peerName;
  const showFingerprint = Boolean(
    device && !device.lan_request_sent && (!device.lan_request_id || device.trust !== 'trusted'),
  );

  return (
    <AppBottomSheet visible={visible} onDismiss={busy ? () => {} : onDismiss}>
      <ScrollView contentContainerStyle={s.body} bounces={false}>
        {phase === 'verify' && device ? (
          <>
            <View style={s.headerRow}>
              <View style={[s.badge, { backgroundColor: c.warningContainer }]}>
                <Laptop size={22} color={c.warning as string} />
              </View>
              <View style={s.headerText}>
                <Text style={[s.title, { color: c.textPrimary }]}>{pair(approvalTitle(device))}</Text>
                <Text style={[s.subtitle, { color: c.textSecondary }]}>
                  {approvalDescription(device, pair)}
                </Text>
              </View>
            </View>

            <View style={[s.card, { backgroundColor: c.surfaceMid }]}>
              <View style={s.peerRow}>
                <Text style={[s.peerName, { color: c.textPrimary }]} numberOfLines={1}>
                  {displayName}
                </Text>
                <Text style={[s.peerId, { color: c.textSecondary }]} numberOfLines={1}>
                  {device.id.slice(0, 12)}
                </Text>
              </View>

              {showFingerprint ? (
                <FingerprintVerifyPanel
                  fingerprint={device.fingerprint}
                  snapshotKey={approvalKey}
                  compactFixedHeight
                  surfaceColor={c.surfaceLow}
                />
              ) : null}
            </View>

            {scopeOptions && selectedScope ? (
              <View style={[s.scopeRow, { backgroundColor: c.surfaceMid }]}>
                <View style={s.scopeText}>
                  <Text style={[s.scopeTitle, { color: c.textPrimary }]} numberOfLines={1}>
                    {pair(approvalScopeSummary(selectedScope).label)}
                  </Text>
                  <Text style={[s.scopeHint, { color: c.textSecondary }]} numberOfLines={1}>
                    {pair(approvalScopeSummary(selectedScope).hint)}
                  </Text>
                </View>
                <AppHost matchContents>
                  <Box>
                    <AppButton
                      testID="devices-approve-options"
                      title={pair('changeMethod')}
                      variant="text"
                      size="regular"
                      disabled={busy}
                      onPress={() => setOptionsFor(approvalKey)}
                    />
                    <DropdownMenu
                      expanded={!busy && optionsFor === approvalKey}
                      onDismissRequest={() => setOptionsFor(null)}
                    >
                      <DropdownMenu.Items>
                        {scopeOptions.map(({ scope, label }) => (
                          <DropdownMenuItem
                            key={scope}
                            enabled={!busy}
                            modifiers={[testID('devices-approve-option-' + scope)]}
                            onClick={() => {
                              setOptionsFor(null);
                              setScopeOverride({ key: approvalKey, scope });
                            }}
                          >
                            <DropdownMenuItem.Text>
                              <ComposeText>
                                {(selectedScope === scope ? '✓ ' : '') + pair(label)}
                              </ComposeText>
                            </DropdownMenuItem.Text>
                          </DropdownMenuItem>
                        ))}
                      </DropdownMenu.Items>
                    </DropdownMenu>
                  </Box>
                </AppHost>
              </View>
            ) : null}

            {errorMessage ? (
              <View style={[s.errorBox, { backgroundColor: c.errorContainer }]}>
                <Text style={[s.errorText, { color: c.onErrorContainer }]}>{errorMessage}</Text>
              </View>
            ) : null}

            <View style={s.actions}>
              {action ? (
                <AppHost matchContents={{ vertical: true }}>
                  <AppButton
                    testID={
                      action.scope ? 'devices-approve-' + action.scope : 'devices-approve-confirm'
                    }
                    title={pair(action.label)}
                    variant="filled"
                    size="large"
                    fullWidth
                    disabled={busy}
                    onPress={() => onApprove(action.scope)}
                  />
                </AppHost>
              ) : null}
              <View style={s.escapeRow}>
                {canReject ? (
                  <View style={s.escapeCell}>
                    <AppHost matchContents={{ vertical: true }}>
                      <AppButton
                        testID="devices-approve-reject"
                        title={device.lan_request_sent ? t('common:action.cancel') : pair('reject')}
                        variant="text"
                        fullWidth
                        colors={{ contentColor: c.error }}
                        disabled={busy}
                        onPress={onReject}
                      />
                    </AppHost>
                  </View>
                ) : null}
                <View style={s.escapeCell}>
                  <AppHost matchContents={{ vertical: true }}>
                    <AppButton
                      testID="devices-approve-cancel"
                      title={pair('later')}
                      variant="text"
                      fullWidth
                      disabled={busy}
                      onPress={onDismiss}
                    />
                  </AppHost>
                </View>
              </View>
            </View>
          </>
        ) : phase === 'waiting-remote' ? (
          <View style={s.centerStage}>
            <ActivityIndicator size="large" color={c.accent} />
            <Text style={[s.centerTitle, { color: c.textPrimary }]}>
              {pair('waitingRemoteHeadline', { name: displayName })}
            </Text>
            <Text style={[s.centerBody, { color: c.textSecondary }]}>
              {pair('waitingRemoteBody')}
            </Text>
            <View style={s.centerAction}>
              <AppHost matchContents={{ vertical: true }}>
                <AppButton
                  testID="devices-approve-done"
                  title={pair('waitInBackground')}
                  variant="tonal"
                  size="large"
                  fullWidth
                  onPress={onDismiss}
                />
              </AppHost>
            </View>
          </View>
        ) : (
          <View style={s.centerStage}>
            <View style={[s.checkCircle, { backgroundColor: c.successContainer }]}>
              <Check size={30} color={c.success as string} />
            </View>
            <Text style={[s.centerTitle, { color: c.textPrimary }]}>
              {pair('connectedHeadline', { name: displayName })}
            </Text>
            <Text style={[s.centerBody, { color: c.textSecondary }]}>{pair('connectedBody')}</Text>
            <View style={s.centerAction}>
              <AppHost matchContents={{ vertical: true }}>
                <AppButton
                  testID="devices-approve-done"
                  title={t('common:action.done')}
                  variant="filled"
                  size="large"
                  fullWidth
                  onPress={onDismiss}
                />
              </AppHost>
            </View>
          </View>
        )}
      </ScrollView>
    </AppBottomSheet>
  );
}

const s = StyleSheet.create({
  body: {
    paddingHorizontal: 20,
    paddingBottom: 14,
    gap: 12,
  },
  headerRow: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 14,
  },
  badge: {
    width: 44,
    height: 44,
    borderRadius: 14,
    alignItems: 'center',
    justifyContent: 'center',
  },
  headerText: {
    flex: 1,
    gap: 2,
  },
  title: {
    fontSize: 19,
    fontWeight: '700',
  },
  subtitle: {
    fontSize: 13.5,
    lineHeight: 19,
  },
  card: {
    borderRadius: 18,
    padding: 14,
    gap: 10,
  },
  peerRow: {
    flexDirection: 'row',
    alignItems: 'baseline',
    justifyContent: 'space-between',
    gap: 12,
  },
  peerName: {
    flex: 1,
    fontSize: 16,
    fontWeight: '600',
  },
  peerId: {
    fontSize: 12,
    fontVariant: ['tabular-nums'],
  },
  scopeRow: {
    flexDirection: 'row',
    alignItems: 'center',
    justifyContent: 'space-between',
    borderRadius: 14,
    paddingLeft: 14,
    paddingRight: 6,
    paddingVertical: 8,
    gap: 8,
  },
  scopeText: {
    flex: 1,
    gap: 2,
  },
  scopeTitle: {
    fontSize: 13.5,
    fontWeight: '600',
  },
  scopeHint: {
    fontSize: 11.5,
  },
  errorBox: {
    borderRadius: 12,
    padding: 12,
  },
  errorText: {
    fontSize: 14,
    lineHeight: 20,
    textAlign: 'center',
  },
  actions: {
    gap: 4,
  },
  escapeRow: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 8,
  },
  escapeCell: {
    flex: 1,
  },
  centerStage: {
    alignItems: 'center',
    paddingTop: 12,
    gap: 12,
  },
  checkCircle: {
    width: 60,
    height: 60,
    borderRadius: 30,
    alignItems: 'center',
    justifyContent: 'center',
  },
  centerTitle: {
    fontSize: 20,
    fontWeight: '700',
    textAlign: 'center',
  },
  centerBody: {
    fontSize: 14,
    lineHeight: 21,
    textAlign: 'center',
    paddingHorizontal: 12,
  },
  centerAction: {
    width: '100%',
    paddingTop: 8,
  },
});
