import { useEffect, useRef, useState } from 'react';
import { AppState, StyleSheet, Text, View } from 'react-native';
import { useTranslation } from 'react-i18next';

import { AppButton, AppHost, AppTextField } from '@/components/ui';
import { parseEngineError, unicEngineNative } from '@/engine/nativeModule';
import { useEngineStore } from '@/engine/store';
import type { EngineDevice, SensitiveTicket } from '@/engine/types';
import { useTheme } from '@/hooks/useTheme';
import { managedDERPView } from '@/screens/settings/managedDERP';
import { useMessageStore } from '@/stores/messageStore';
import { normalizeFingerprint } from './fingerprintCat';
import { deviceDisplayName, formatFingerprintLines } from './pairingUtils';

type RecoveryAction = 'issue' | 'join';

export function derpRecoveryDevice(device: EngineDevice): boolean {
  return device.trust === 'trusted' && Boolean(normalizeFingerprint(device.fingerprint)) &&
    Boolean(device.bindings?.some((binding) => binding.instance_id === 'builtin.tailcat' && binding.state === 'authorized'));
}

function recoveryError(error: unknown, action: RecoveryAction): string {
  switch (parseEngineError(error).code) {
    case 'expired':
    case 'resource_expired':
      return 'expired';
    case 'identity_mismatch':
    case 'permission_denied':
      return 'identityChanged';
    case 'invalid_argument':
      if (action === 'join') return 'invalid';
      break;
  }
  return action === 'issue' ? 'issueFailed' : 'joinFailed';
}

export function DERPRecoveryPanel({ device, onClose }: { device: EngineDevice; onClose: () => void }) {
  const { t } = useTranslation();
  const { theme } = useTheme();
  const c = theme.colors;
  const active = useEngineStore((state) => state.snapshot?.runtime === 'active' && state.snapshot.settings.value.sync.enabled);
  const canIssue = useEngineStore((state) => {
    const preview = managedDERPView(state.snapshot);
    return preview.canSwitch || preview.canCancel || preview.canRollback;
  });
  const fingerprint = normalizeFingerprint(device.fingerprint) ?? '';
  const formattedFingerprint = formatFingerprintLines(fingerprint.match(/.{4}/g)?.join(' ') ?? '');
  const [action, setAction] = useState<RecoveryAction | null>(null);
  const [input, setInput] = useState('');
  const [output, setOutput] = useState<SensitiveTicket | null>(null);
  const [message, setMessage] = useState('');
  const [busy, setBusy] = useState(false);
  const running = useRef(false);
  const mounted = useRef(false);
  const epoch = useRef(0);
  const tr = (key: string, values?: Record<string, string>) => t(`settingsSync:recovery.${key}`, values);

  useEffect(() => {
    mounted.current = true;
    const sub = AppState.addEventListener('change', (state) => {
      if (state !== 'background') return;
      epoch.current++;
      setAction(null);
      setInput('');
      setOutput(null);
      setMessage('');
    });
    return () => {
      mounted.current = false;
      epoch.current++;
      sub.remove();
    };
  }, []);

  useEffect(() => {
    if (!output) return;
    const timeout = setTimeout(() => {
      setOutput(null);
      setMessage('expired');
    }, Math.max(0, output.expires_at_ms - Date.now()));
    return () => clearTimeout(timeout);
  }, [output]);

  const select = (next: RecoveryAction) => {
    if (running.current) return;
    setAction(next);
    setInput('');
    setOutput(null);
    setMessage('');
  };

  const submit = async () => {
    if (!action || !active || (action === 'issue' && !canIssue) || running.current) return;
    const current = useEngineStore.getState().devices.find((peer) => peer.id === device.id);
    if (!current || !derpRecoveryDevice(current) || normalizeFingerprint(current.fingerprint) !== fingerprint) {
      setMessage('identityChanged');
      return;
    }
    const ticket = input.trim();
    if (action === 'join' && (!ticket.startsWith('unic-recovery-v1:') || ticket.length > 20 * 1024)) {
      setMessage('invalid');
      return;
    }
    const started = epoch.current;
    running.current = true;
    setBusy(true);
    setMessage('');
    try {
      if (action === 'issue') {
        const issued = await unicEngineNative.exportDERPRecovery(current.id, fingerprint);
        if (!mounted.current || started !== epoch.current) return;
        if (!issued.ticket || !Number.isFinite(issued.expires_at_ms) || issued.expires_at_ms <= Date.now()) {
          setMessage('expired');
        } else {
          setOutput(issued);
        }
      } else {
        await unicEngineNative.joinDERPRecovery(ticket, fingerprint);
        if (!mounted.current || started !== epoch.current) return;
        setInput('');
        useMessageStore.getState().showMessage(tr('updated'), 'success');
        onClose();
      }
    } catch (error) {
      if (mounted.current && started === epoch.current) setMessage(recoveryError(error, action));
    } finally {
      running.current = false;
      if (mounted.current) setBusy(false);
    }
  };

  const copy = async () => {
    if (!output || running.current || output.expires_at_ms <= Date.now()) return;
    const started = epoch.current;
    try {
      await unicEngineNative.copyPairingTicket(output.ticket, output.expires_at_ms);
      if (mounted.current && started === epoch.current) {
        useMessageStore.getState().showMessage(t('common:action.copied'), 'success');
      }
    } catch {
      if (mounted.current && started === epoch.current) {
        setMessage(output.expires_at_ms <= Date.now() ? 'expired' : 'copyFailed');
      }
    }
  };

  if (!derpRecoveryDevice(device)) return null;
  return (
    <View style={styles.panel}>
      <Text style={[styles.title, { color: c.textPrimary }]}>{deviceDisplayName(device)}</Text>
      {action === null ? (
        <>
          <Text style={{ color: c.textSecondary }}>{tr('instructions')}</Text>
          <AppHost matchContents={{ vertical: true }}>
            <AppButton title={tr('issue')} fullWidth disabled={!canIssue || busy} onPress={() => select('issue')} />
          </AppHost>
          <AppHost matchContents={{ vertical: true }}>
            <AppButton title={tr('join')} variant="tonal" fullWidth disabled={!active || busy} onPress={() => select('join')} />
          </AppHost>
        </>
      ) : (
        <>
          <Text style={{ color: c.textSecondary }}>{tr('compare')}</Text>
          <Text testID="derp-recovery-fingerprint" style={[styles.fingerprint, { color: c.textPrimary }]}>
            {formattedFingerprint}
          </Text>
          {action === 'join' ? (
            <AppHost matchContents={{ vertical: true }}>
              <AppTextField
                value={input}
                onChangeText={(value) => {
                  setInput(value.slice(0, 20 * 1024));
                  setMessage('');
                }}
                label={tr('ticket')}
                placeholder={tr('paste')}
                disabled={busy}
                secure
                fullWidth
                testID="derp-recovery-ticket"
              />
            </AppHost>
          ) : null}
          {output ? (
            <>
              <Text style={{ color: c.textSecondary }}>
                {tr('share', { time: new Date(output.expires_at_ms).toLocaleTimeString() })}
              </Text>
              <AppHost matchContents={{ vertical: true }}>
                <AppButton title={tr('copy')} fullWidth onPress={() => void copy()} />
              </AppHost>
            </>
          ) : (
            <AppHost matchContents={{ vertical: true }}>
              <AppButton
                title={tr(action === 'issue' ? 'confirmIssue' : 'confirmJoin')}
                fullWidth
                disabled={busy || !active || (action === 'issue' ? !canIssue : !input.trim())}
                onPress={() => void submit()}
              />
            </AppHost>
          )}
        </>
      )}
      {message ? <Text accessibilityRole="alert" style={{ color: c.error }}>{tr(message)}</Text> : null}
      <AppHost matchContents={{ vertical: true }}>
        <AppButton title={t('common:action.close')} variant="text" fullWidth disabled={busy} onPress={onClose} />
      </AppHost>
    </View>
  );
}

const styles = StyleSheet.create({
  panel: { alignSelf: 'stretch', gap: 12, paddingVertical: 8 },
  title: { fontSize: 18, fontWeight: '600' },
  fingerprint: { fontFamily: 'monospace', fontSize: 18, lineHeight: 25, fontWeight: '600' },
});
