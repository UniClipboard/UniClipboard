import { useCallback, useRef, useState } from 'react';
import { Alert } from 'react-native';
import { useFocusEffect } from '@react-navigation/native';
import { useTranslation } from 'react-i18next';

import { unicEngineNative } from '@/engine/nativeModule';
import { useEngineStore } from '@/engine/store';
import type { FileCacheState } from '@/engine/types';
import { useMessageStore } from '@/stores/messageStore';
import { formatStorageBytes } from './sizeLimits';

// A full disk inventory belongs to the visible page, not the history event
// loop. Re-read on entry and after cleanup. Ignore results after navigation.
export function useStorageUsage(active = true) {
  const { t } = useTranslation();
  const instance = useEngineStore((s) => s.snapshot?.instance_id);
  const [usage, setUsage] = useState<FileCacheState | null>(null);
  const [purging, setPurging] = useState(false);
  const session = useRef(0);
  const request = useRef(0);
  const refresh = useCallback(async () => {
    const id = ++request.current;
    const next = await unicEngineNative.getFileCacheState().catch(() => null);
    if (id === request.current) setUsage(next);
  }, []);

  useFocusEffect(useCallback(() => {
    if (!active || !instance) return;
    setUsage(null);
    setPurging(false);
    void refresh();
    return () => {
      session.current++;
      request.current++;
    };
  }, [active, instance, refresh]));

  const clean = async () => {
    const current = session.current;
    setPurging(true);
    try {
      await useEngineStore.getState().clearPreviews();
      if (session.current === current) {
        useMessageStore.getState().showMessage(t('settingsStorage:cache.cleared'), 'success');
      }
    } catch {
      if (session.current === current) Alert.alert(t('settingsStorage:cache.clearFailed'));
    } finally {
      if (session.current === current) {
        setPurging(false);
        void refresh();
      }
    }
  };

  const parts = [
    ['received', usage?.received_bytes],
    ['database', usage?.database_bytes],
    ['cache', usage?.cache_bytes],
    ['app', usage?.app_bytes],
  ] as const;
  const known = parts.reduce((sum, [, size]) => sum + (size ?? 0), 0);
  const rows = [
    ...parts,
    ['other', usage && Math.max(0, usage.total_bytes - known)] as const,
  ].map(([key, size]) => ({
    key,
    title: t(`settingsStorage:overview.${key}`),
    value: size == null ? '—' : formatStorageBytes(size),
    bytes: size ?? 0,
  }));

  return {
    confirmClean: () => Alert.alert(
      t('settingsStorage:cache.clearDialogTitle'),
      t('settingsStorage:cache.clearDialogMessage'),
      [
        { text: t('common:action.cancel'), style: 'cancel' },
        { text: t('settingsStorage:cleanUp'), onPress: () => void clean() },
      ],
    ),
    total: usage ? formatStorageBytes(usage.total_bytes) : '—',
    totalTitle: t(usage && usage.app_bytes == null ? 'settingsStorage:overview.data' : 'settingsStorage:overview.totalLabel'),
    rows,
    clean,
    purging,
  };
}
