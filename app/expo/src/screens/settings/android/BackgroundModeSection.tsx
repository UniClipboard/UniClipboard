/**
 * 后台运行模式二级页(Android) — 普通模式与 Unic Magisk 模式的配置、运行态核验与恢复。
 *
 * 严格使用本机可验证信号（BackgroundSyncStatus + RootModeProbeState）：
 * - 普通模式下：展示模式说明与 3 步可验证准备检查（兼容模块 → 重启生效 → Shizuku 授权），
 *   全部满足后允许显式启用 Magisk 模式；
 * - Magisk 模式下：展示已确认模式、实际同步状态与可验证事实，针对 Shizuku 缺失、启动失败/切换失败
 *   提供专属恢复动作，并始终提供安全的「切回普通模式」退路（完整保留档案、配对与历史）。
 */
import { memo, useCallback, useEffect, useState } from 'react';
import { AppState } from 'react-native';
import { useFocusEffect } from '@react-navigation/native';
import {
  AlertDialog,
  Column,
  Spacer,
  Text as ComposeText,
  TextButton,
} from '@expo/ui/jetpack-compose';
import { fillMaxWidth, height as heightModifier } from '@expo/ui/jetpack-compose/modifiers';
import { useTranslation } from 'react-i18next';

import {
  isRootModeRecoveryState,
  parseEngineError,
  unicEngineNative,
  type RootModeProbeState,
} from '@/engine/nativeModule';
import { useEngineStore } from '@/engine/store';
import type { BackgroundSyncStatus } from '@/engine/types';
import { useMessageStore } from '@/stores/messageStore';
import {
  continueBackgroundClipboardSetup,
  getBackgroundClipboardSetupState,
  SHIZUKU_START_COMMAND,
} from '@/utils/backgroundClipboardAccess';
import { useClipboardAccessMethodSheet } from '../ClipboardAccessMethodSheet';
import { SettingsSectionItem } from '../SettingsSectionItem';
import { resolveBackgroundModeSummary } from './backgroundModeState';
import { SettingsHeroCard } from './SettingsHeroCard';
import { SettingsListRow } from './SettingsListRow';

const ICONS = {
  layers: require('../../../assets/icons/layers.xml'),
  check: require('../../../assets/icons/check.xml'),
  checkCircle: require('../../../assets/icons/check_circle.xml'),
  error: require('../../../assets/icons/error.xml'),
  terminal: require('../../../assets/icons/terminal.xml'),
  restart: require('../../../assets/icons/restart_alt.xml'),
  info: require('../../../assets/icons/info.xml'),
  privacy: require('../../../assets/icons/privacy_tip.xml'),
};

interface ModeDialog {
  title: string;
  text: string;
  confirmLabel: string;
  onConfirm: () => void;
}

export const BackgroundModeSection = memo(function BackgroundModeSection() {
  const { t } = useTranslation('settingsBackground');
  const showMessage = useMessageStore((s) => s.showMessage);
  const showRootModeRecovery = useEngineStore((s) => s.showRootModeRecovery);
  const { openShizukuSetupSheet, openRestrictionSheet, closeSheet } =
    useClipboardAccessMethodSheet();

  const [status, setStatus] = useState<BackgroundSyncStatus | null>(null);
  const [rootProbeState, setRootProbeState] = useState<RootModeProbeState | null>(null);
  const [busy, setBusy] = useState(false);
  const [dialog, setDialog] = useState<ModeDialog | null>(null);

  const refresh = useCallback(async () => {
    try {
      const [bg, probe] = await Promise.all([
        unicEngineNative.getBackgroundSyncStatus(),
        unicEngineNative.getRootModeProbeState().catch(() => null),
      ]);
      setStatus(bg);
      setRootProbeState(probe);
      if (isRootModeRecoveryState(probe)) {
        showRootModeRecovery(probe);
      }
      return { bg, probe };
    } catch {
      return null;
    }
  }, [showRootModeRecovery]);

  useFocusEffect(
    useCallback(() => {
      void refresh();
    }, [refresh])
  );

  useEffect(() => {
    const appSub = AppState.addEventListener('change', (state) => {
      if (state === 'active') void refresh();
    });
    const nativeSub = unicEngineNative.addBackgroundSyncStateListener(() => {
      void refresh();
    });
    return () => {
      appSub.remove();
      nativeSub.remove();
    };
  }, [refresh]);

  const showError = useCallback(
    (error: unknown) => {
      const parsed = parseEngineError(error);
      showMessage(
        t(`errors:engine.${parsed.code}`, {
          defaultValue: t('rootProbe.requestFailed'),
        }),
        'error'
      );
    },
    [showMessage, t]
  );

  const requestModeChange = useCallback(
    async (enableMagisk: boolean) => {
      if (busy) return;
      setBusy(true);
      try {
        await unicEngineNative.requestRootModeProbe(enableMagisk);
        showRootModeRecovery('pending');
      } catch (error: unknown) {
        showError(error);
      } finally {
        setBusy(false);
      }
    },
    [busy, showError, showRootModeRecovery]
  );

  const handleConfigureShizuku = useCallback(async () => {
    try {
      let latest = status;
      if (latest && latest.clipboard_access_method !== 'shizuku') {
        latest = await unicEngineNative.updateBackgroundSyncConfig({
          clipboard_access_method: 'shizuku',
        });
        setStatus(latest);
      }
      if (!latest) return;
      const setup = getBackgroundClipboardSetupState(latest.authorization);
      if (setup.status === 'ready') {
        showMessage(t('advanced.clipboardAccess.setup.completed'), 'success');
        return;
      }
      if (setup.issue === 'system-restriction') {
        openRestrictionSheet({
          onConfirm: () => {
            closeSheet();
            void continueBackgroundClipboardSetup('shizuku', latest!.authorization).then(() =>
              refresh()
            );
          },
        });
        return;
      }
      const stage = setup.issue === 'service-unavailable' ? 'notRunning' : 'authorize';
      openShizukuSetupSheet({
        stage,
        command: SHIZUKU_START_COMMAND,
        onAction: () => {
          void continueBackgroundClipboardSetup('shizuku', latest!.authorization).then(() =>
            refresh()
          );
        },
        onCheck: () => {
          void refresh().then((res) => {
            if (!res) return;
            const nextSetup = getBackgroundClipboardSetupState(res.bg.authorization);
            if (nextSetup.status === 'ready') {
              closeSheet();
              showMessage(t('advanced.clipboardAccess.setup.completed'), 'success');
            }
          });
        },
      });
    } catch (error: unknown) {
      showError(error);
    }
  }, [
    closeSheet,
    openRestrictionSheet,
    openShizukuSetupSheet,
    refresh,
    showError,
    showMessage,
    status,
    t,
  ]);

  const confirmEnableMagisk = useCallback(() => {
    setDialog({
      title: t('mode.dialog.enableMagisk.title'),
      text: t('mode.dialog.enableMagisk.text'),
      confirmLabel: t('mode.dialog.enableMagisk.confirm'),
      onConfirm: () => void requestModeChange(true),
    });
  }, [requestModeChange, t]);

  const confirmReturnOrdinary = useCallback(() => {
    setDialog({
      title: t('mode.dialog.returnOrdinary.title'),
      text: t('mode.dialog.returnOrdinary.text'),
      confirmLabel: t('mode.dialog.returnOrdinary.confirm'),
      onConfirm: () => void requestModeChange(false),
    });
  }, [requestModeChange, t]);

  const handleRecheck = useCallback(async () => {
    const res = await refresh();
    if (!res) return;
    if (res.probe === null) {
      showMessage(t('mode.toast.moduleNotDetected'), 'error');
    } else {
      showMessage(t('mode.toast.statusRefreshed'), 'success');
    }
  }, [refresh, showMessage, t]);

  if (status === null) {
    return (
      <Column modifiers={[fillMaxWidth()]}>
        <SettingsHeroCard tone="neutral" contentPadding={8}>
          <SettingsListRow
            testID="background-mode-loading"
            title={t('live.loading', { ns: 'settings' })}
          />
        </SettingsHeroCard>
      </Column>
    );
  }

  const summary = resolveBackgroundModeSummary(status, rootProbeState);
  const dialogNode = dialog ? (
    <AlertDialog onDismissRequest={() => setDialog(null)}>
      <AlertDialog.Title>
        <ComposeText>{dialog.title}</ComposeText>
      </AlertDialog.Title>
      <AlertDialog.Text>
        <ComposeText>{dialog.text}</ComposeText>
      </AlertDialog.Text>
      <AlertDialog.ConfirmButton>
        <TextButton
          onClick={() => {
            const fn = dialog.onConfirm;
            setDialog(null);
            fn();
          }}
        >
          <ComposeText>{dialog.confirmLabel}</ComposeText>
        </TextButton>
      </AlertDialog.ConfirmButton>
      <AlertDialog.DismissButton>
        <TextButton onClick={() => setDialog(null)}>
          <ComposeText>{t('action.cancel', { ns: 'common' })}</ComposeText>
        </TextButton>
      </AlertDialog.DismissButton>
    </AlertDialog>
  ) : null;

  // ── Active or Recovering Magisk Mode ──
  if (summary.confirmedMode === 'magisk') {
    const heroTone =
      summary.magiskHealth === 'running'
        ? 'primary'
        : summary.magiskHealth === 'unavailable' ||
            summary.magiskHealth === 'blocked' ||
            summary.magiskHealth === 'failed-disable'
          ? 'error'
          : 'neutral';

    return (
      <Column modifiers={[fillMaxWidth()]}>
        <SettingsHeroCard tone={heroTone} contentPadding={8}>
          <SettingsListRow
            testID="background-mode-magisk-status"
            icon={summary.requiresAttention ? ICONS.error : ICONS.layers}
            title={t(`mode.magiskStatus.${summary.magiskHealth}.title`)}
            description={t(`mode.magiskStatus.${summary.magiskHealth}.desc`)}
          />
        </SettingsHeroCard>

        {summary.magiskHealth === 'missing-shizuku' ? (
          <>
            <Spacer modifiers={[heightModifier(24)]} />
            <SettingsSectionItem variant="grouped" title={t('mode.sections.recovery')}>
              <SettingsListRow
                key="magisk-fix-shizuku"
                testID="background-mode-fix-shizuku"
                tone="warning"
                icon={ICONS.error}
                title={t('mode.recovery.missingShizuku.title')}
                description={t('mode.recovery.missingShizuku.desc')}
                trailing={{ pill: t('mode.recovery.missingShizuku.action') }}
                onPress={() => void handleConfigureShizuku()}
              />
            </SettingsSectionItem>
          </>
        ) : null}

        {summary.magiskHealth === 'unavailable' ||
        summary.magiskHealth === 'blocked' ||
        summary.magiskHealth === 'failed-disable' ? (
          <>
            <Spacer modifiers={[heightModifier(24)]} />
            <SettingsSectionItem variant="grouped" title={t('mode.sections.recovery')}>
              {summary.magiskHealth === 'unavailable' ? (
                <SettingsListRow
                  key="magisk-retry"
                  testID="background-mode-retry"
                  icon={ICONS.restart}
                  title={t('mode.recovery.retryMagisk.title')}
                  description={t('mode.recovery.retryMagisk.desc')}
                  trailing={{ action: t('action.retry', { ns: 'common' }) }}
                  disabled={busy}
                  onPress={() => void requestModeChange(true)}
                />
              ) : null}
              <SettingsListRow
                key="magisk-recheck"
                testID="background-mode-recheck"
                icon={ICONS.info}
                iconTone="muted"
                title={t('mode.actions.recheck')}
                description={t('mode.actions.recheckDesc')}
                onPress={() => void handleRecheck()}
              />
            </SettingsSectionItem>
          </>
        ) : null}

        <Spacer modifiers={[heightModifier(24)]} />
        <SettingsSectionItem variant="grouped" title={t('mode.sections.facts')}>
          <SettingsListRow
            key="fact-mode"
            title={t('mode.facts.confirmedMode')}
            description={t('mode.names.magisk')}
          />
          <SettingsListRow
            key="fact-clipboard"
            title={t('mode.facts.clipboard')}
            description={
              summary.shizukuReady
                ? t('mode.facts.clipboardReady')
                : t('mode.facts.clipboardNeedsShizuku')
            }
          />
        </SettingsSectionItem>

        <Spacer modifiers={[heightModifier(24)]} />
        <SettingsSectionItem variant="grouped" title={t('mode.sections.behavior')}>
          <SettingsListRow
            key="behavior-recents"
            icon={ICONS.privacy}
            iconTone="muted"
            title={t('mode.behavior.recentsVsForceStop.title')}
            description={t('mode.behavior.recentsVsForceStop.desc')}
          />
          <SettingsListRow
            key="behavior-profile"
            icon={ICONS.layers}
            iconTone="muted"
            title={t('mode.behavior.singleProfile.title')}
            description={t('mode.behavior.singleProfile.desc')}
          />
        </SettingsSectionItem>

        <Spacer modifiers={[heightModifier(24)]} />
        <SettingsSectionItem
          variant="grouped"
          title={t('mode.sections.leave')}
          footer={t('mode.returnOrdinaryFooter')}
          dialogs={dialogNode}
        >
          <SettingsListRow
            key="return-ordinary"
            testID="background-mode-return-ordinary"
            icon={ICONS.restart}
            title={t('mode.actions.returnOrdinary')}
            description={t('mode.actions.returnOrdinaryDesc')}
            trailing={{ action: t('mode.actions.switchNow') }}
            disabled={busy || !summary.canReturnToOrdinary}
            onPress={confirmReturnOrdinary}
          />
        </SettingsSectionItem>
      </Column>
    );
  }

  // ── Ordinary Mode + Optional Unic Magisk Setup Flow ──
  return (
    <Column modifiers={[fillMaxWidth()]}>
      <SettingsHeroCard tone="primary" contentPadding={8}>
        <SettingsListRow
          testID="background-mode-ordinary-active"
          icon={ICONS.checkCircle}
          title={t('mode.ordinaryActive.title')}
          description={t('mode.ordinaryActive.desc')}
        />
      </SettingsHeroCard>

      {summary.magiskHealth === 'failed-enable' ? (
        <>
          <Spacer modifiers={[heightModifier(16)]} />
          <SettingsSectionItem variant="grouped">
            <SettingsListRow
              key="magisk-enable-failed"
              testID="background-mode-enable-failed"
              tone="warning"
              icon={ICONS.error}
              title={t('mode.magiskStatus.failed-enable.title')}
              description={t('mode.magiskStatus.failed-enable.desc')}
              trailing={{ pill: t('mode.actions.recheck') }}
              onPress={() => void handleRecheck()}
            />
          </SettingsSectionItem>
        </>
      ) : null}

      <Spacer modifiers={[heightModifier(24)]} />
      <SettingsSectionItem
        variant="grouped"
        title={t('mode.sections.magiskOptional')}
      >
        <SettingsListRow
          key="magisk-overview"
          icon={ICONS.layers}
          title={t('mode.magiskOverview.title')}
          description={t('mode.magiskOverview.desc')}
        />
        <SettingsListRow
          key="magisk-recents-note"
          icon={ICONS.privacy}
          iconTone="muted"
          title={t('mode.behavior.recentsVsForceStop.title')}
          description={t('mode.behavior.recentsVsForceStop.desc')}
        />
      </SettingsSectionItem>

      <Spacer modifiers={[heightModifier(24)]} />
      <SettingsSectionItem variant="grouped" title={t('mode.sections.setupChecklist')}>
        <SettingsListRow
          key="step-module"
          testID="background-mode-step-module"
          icon={summary.moduleDetected ? ICONS.check : ICONS.info}
          iconTone={summary.moduleDetected ? 'primary' : 'muted'}
          title={t('mode.setup.step1.title')}
          description={
            summary.moduleDetected
              ? t('mode.setup.step1.done')
              : t('mode.setup.step1.pending')
          }
          trailing={
            summary.moduleDetected
              ? { text: t('mode.setup.readyBadge') }
              : { action: t('mode.actions.recheck') }
          }
          onPress={summary.moduleDetected ? undefined : () => void handleRecheck()}
        />
        <SettingsListRow
          key="step-reboot"
          testID="background-mode-step-reboot"
          icon={summary.moduleDetected ? ICONS.check : ICONS.restart}
          iconTone={summary.moduleDetected ? 'primary' : 'muted'}
          title={t('mode.setup.step2.title')}
          description={
            summary.moduleDetected
              ? t('mode.setup.step2.done')
              : t('mode.setup.step2.pending')
          }
          trailing={
            summary.moduleDetected ? { text: t('mode.setup.readyBadge') } : 'none'
          }
        />
        <SettingsListRow
          key="step-shizuku"
          testID="background-mode-step-shizuku"
          tone={summary.shizukuReady ? 'default' : 'warning'}
          icon={summary.shizukuReady ? ICONS.check : ICONS.terminal}
          title={t('mode.setup.step3.title')}
          description={
            summary.shizukuReady
              ? t('mode.setup.step3.done')
              : t('mode.setup.step3.pending')
          }
          trailing={
            summary.shizukuReady
              ? { text: t('mode.setup.readyBadge') }
              : { pill: t('mode.setup.step3.action') }
          }
          onPress={summary.shizukuReady ? undefined : () => void handleConfigureShizuku()}
        />
      </SettingsSectionItem>

      <Spacer modifiers={[heightModifier(24)]} />
      <SettingsSectionItem
        variant="grouped"
        title={t('mode.sections.activate')}
        footer={
          summary.canEnableMagisk
            ? t('mode.setup.activateReadyFooter')
            : t('mode.setup.activateBlockedFooter')
        }
        dialogs={dialogNode}
      >
        <SettingsListRow
          key="enable-magisk"
          testID="background-mode-enable-magisk"
          icon={ICONS.layers}
          title={t('mode.actions.enableMagisk')}
          description={t('mode.actions.enableMagiskDesc')}
          trailing={
            summary.canEnableMagisk
              ? { action: t('mode.actions.enableNow') }
              : 'none'
          }
          disabled={busy || !summary.canEnableMagisk}
          onPress={summary.canEnableMagisk ? confirmEnableMagisk : undefined}
        />
      </SettingsSectionItem>
    </Column>
  );
});
