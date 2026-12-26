import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useRef,
  useState,
  type PropsWithChildren,
} from 'react';
import {
  AlertDialog,
  Column,
  Host,
  LinearProgressIndicator,
  Text,
  TextButton,
} from '@expo/ui/jetpack-compose';
import { fillMaxWidth } from '@expo/ui/jetpack-compose/modifiers';
import { StyleSheet } from 'react-native';
import { useTranslation } from 'react-i18next';

import { unicEngineNative } from '@/engine/nativeModule';
import { EngineError } from '@/engine/types';
import { useTheme } from '@/hooks/useTheme';
import i18n from '@/i18n';
import { storeManagesUpdates } from '@/lib/distribution';
import { useMessageStore } from '@/stores/messageStore';
import { MATERIAL_SEED_COLOR } from '@/theme/colors';
import {
  checkForAndroidUpdate,
  checkForAutomaticAndroidUpdate,
  cleanOldAndroidUpdateCache,
  downloadAndInstallAndroidUpdate,
  getInstalledAndroidIdentity,
  type AndroidApkSource,
  type AndroidUpdateChannel,
  type AndroidUpdateCheckResult,
} from './androidUpdater';

interface AndroidUpdateState {
  availableUpdate: AndroidUpdateCheckResult | null;
  isCheckingUpdate: boolean;
  isDownloading: boolean;
  downloadProgress: number;
  runUpdateCheck: (channel: AndroidUpdateChannel) => Promise<void>;
  clearUpdate: () => void;
  openUpdateDialog: () => void;
}

const AndroidUpdateContext = createContext<AndroidUpdateState | null>(null);

export function useAndroidUpdate() {
  const update = useContext(AndroidUpdateContext);
  if (!update) throw new Error('AndroidUpdateHost is required');
  return update;
}

export function AndroidUpdateHost({ children }: PropsWithChildren) {
  const { t } = useTranslation();
  const { theme } = useTheme();
  const showMessage = useMessageStore((s) => s.showMessage);
  const [availableUpdate, setAvailableUpdate] = useState<AndroidUpdateCheckResult | null>(null);
  const [isCheckingUpdate, setIsCheckingUpdate] = useState(false);
  const [dialogOpen, setDialogOpen] = useState(false);
  const [isDownloading, setIsDownloading] = useState(false);
  const [downloadProgress, setDownloadProgress] = useState(0);
  const checkGenerationRef = useRef(0);

  const publishCheckResult = useCallback((result: AndroidUpdateCheckResult) => {
    setAvailableUpdate(result.hasUpdate ? result : null);
    setDialogOpen(result.hasUpdate);
    void cleanOldAndroidUpdateCache(result.hasUpdate ? result.versionKey : null).catch(() => {});
  }, []);

  useEffect(() => {
    if (storeManagesUpdates) return;
    let active = true;
    const generation = ++checkGenerationRef.current;
    const language = i18n.resolvedLanguage ?? i18n.language ?? 'en';
    void checkForAutomaticAndroidUpdate(language)
      .then((result) => {
        if (active && generation === checkGenerationRef.current && result) {
          publishCheckResult(result);
        }
      })
      .catch(() => {});
    return () => {
      active = false;
    };
  }, [publishCheckResult]);

  useEffect(() => {
    if (storeManagesUpdates) return;
    const subscription = unicEngineNative.addUpdateDownloadProgressListener(({ progress }) => {
      setDownloadProgress(progress);
    });
    return () => subscription.remove();
  }, []);

  const runUpdateCheck = async (channel: AndroidUpdateChannel) => {
    if (storeManagesUpdates) return;
    const generation = ++checkGenerationRef.current;
    const language = i18n.resolvedLanguage ?? i18n.language ?? 'en';
    setIsCheckingUpdate(true);
    try {
      const result = await checkForAndroidUpdate(channel, language);
      if (generation !== checkGenerationRef.current) return;
      publishCheckResult(result);
      if (!result.hasUpdate) showMessage(t('settingsAbout:update.upToDate'), 'success');
    } catch {
      if (generation === checkGenerationRef.current) {
        showMessage(t('settingsAbout:update.checkFailed'), 'error');
      }
    } finally {
      if (generation === checkGenerationRef.current) setIsCheckingUpdate(false);
    }
  };

  const clearUpdate = () => {
    checkGenerationRef.current += 1;
    setIsCheckingUpdate(false);
    setAvailableUpdate(null);
    setDialogOpen(false);
  };

  const handleDownload = async (update: AndroidUpdateCheckResult, source: AndroidApkSource) => {
    if (storeManagesUpdates || isDownloading) return;
    if (!update.artifact) {
      setDialogOpen(false);
      showMessage(t('settingsAbout:download.noSuitableApk'), 'error');
      return;
    }
    setIsDownloading(true);
    setDownloadProgress(0);
    try {
      const outcome = await downloadAndInstallAndroidUpdate(update, source);
      if (outcome.status === 'needs_install_permission') {
        showMessage(t('settingsAbout:download.needsInstallPermission'), 'info');
      }
    } catch (err) {
      if (err instanceof EngineError && err.code === 'cancelled') {
        showMessage(t('settingsAbout:download.canceled'), 'info');
      } else {
        showMessage(t('settingsAbout:download.failed'), 'error');
      }
    } finally {
      setDialogOpen(false);
      setIsDownloading(false);
      setDownloadProgress(0);
    }
  };

  const dialogUpdate = dialogOpen ? availableUpdate : null;
  return (
    <AndroidUpdateContext.Provider
      value={{
        availableUpdate,
        isCheckingUpdate,
        isDownloading,
        downloadProgress,
        runUpdateCheck,
        clearUpdate,
        openUpdateDialog: () => setDialogOpen(true),
      }}
    >
      {children}
      {dialogUpdate ? (
        <Host
          style={StyleSheet.absoluteFill}
          pointerEvents="none"
          colorScheme={theme.isDark ? 'dark' : 'light'}
          seedColor={MATERIAL_SEED_COLOR}
        >
          <AlertDialog onDismissRequest={() => setDialogOpen(false)}>
            <AlertDialog.Title>
              <Text>
                {isDownloading
                  ? t('settingsAbout:download.latestVersion', { version: dialogUpdate.displayVersion })
                  : t('settingsAbout:download.newVersionTitle')}
              </Text>
            </AlertDialog.Title>
            <AlertDialog.Text>
              {isDownloading ? (
                <Column modifiers={[fillMaxWidth()]} verticalArrangement={{ spacedBy: 12 }}>
                  <Text>
                    {downloadProgress >= 1
                      ? t('settingsAbout:download.preparingInstall')
                      : downloadProgress > 0
                        ? t('settingsAbout:download.downloading', {
                            percent: Math.floor(downloadProgress * 100),
                          })
                        : t('settingsAbout:download.downloadingUpdate')}
                  </Text>
                  <LinearProgressIndicator
                    modifiers={[fillMaxWidth()]}
                    progress={downloadProgress > 0 ? downloadProgress : null}
                  />
                  <Text>{t('settingsAbout:download.progressHint')}</Text>
                </Column>
              ) : (
                <Text>
                  {`${t('settingsAbout:download.latestVersion', {
                    version: dialogUpdate.displayVersion,
                  })}\n${t('settingsAbout:download.currentVersion', {
                    version: getInstalledAndroidIdentity().displayVersion,
                  })}${
                    dialogUpdate.releaseNotes
                      ? `\n\n${t('settingsAbout:download.releaseNotes', { notes: dialogUpdate.releaseNotes })}`
                      : ''
                  }`}
                </Text>
              )}
            </AlertDialog.Text>
            <AlertDialog.ConfirmButton>
              {isDownloading ? (
                <TextButton onClick={() => setDialogOpen(false)}>
                  <Text>{t('settingsAbout:download.hideProgress')}</Text>
                </TextButton>
              ) : (
                <TextButton onClick={() => void handleDownload(dialogUpdate, 'r2')}>
                  <Text>{t('settingsAbout:download.r2')}</Text>
                </TextButton>
              )}
            </AlertDialog.ConfirmButton>
            {!isDownloading && (
              <AlertDialog.DismissButton>
                <TextButton onClick={() => void handleDownload(dialogUpdate, 'github')}>
                  <Text>{t('settingsAbout:download.github')}</Text>
                </TextButton>
              </AlertDialog.DismissButton>
            )}
          </AlertDialog>
        </Host>
      ) : null}
    </AndroidUpdateContext.Provider>
  );
}
