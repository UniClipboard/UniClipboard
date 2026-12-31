import { useCallback, useRef, useState } from 'react';
import { Alert, AppState } from 'react-native';
import { useFocusEffect } from '@react-navigation/native';
import { useTranslation } from 'react-i18next';
import { unicEngineNative } from '@/engine/nativeModule';
import type { ExternalAccess } from '@/engine/runtime';
import type { AndroidSettingFieldEdit } from './android/SettingsFieldDialog';

export function useExternalAccess(onEdit: (edit: AndroidSettingFieldEdit) => void) {
  const { t } = useTranslation();
  const [state, setState] = useState<ExternalAccess>();
  const [token, setToken] = useState('');
  const [failed, setFailed] = useState(false);
  const session = useRef(0);
  const [busy, setBusy] = useState(false);
  const pending = useRef(false);
  const run = useCallback(async (action: 'show' | 'rotate' | ExternalAccess | undefined, id: number) => {
    if (id !== session.current) return;
    if (pending.current) { setFailed(true); return; }
    pending.current = true;
    setBusy(true);
    setToken('');
    try {
      if (typeof action === 'string') {
        const value = await unicEngineNative.externalToken(action);
        if (id === session.current) setToken(value);
      } else {
        const value = await unicEngineNative.externalAccess(action);
        if (id === session.current) setState(value);
      }
      if (id === session.current) setFailed(false);
    } catch {
      if (id === session.current) setFailed(true);
    } finally {
      if (id === session.current) { pending.current = false; setBusy(false); }
    }
  }, []);

  useFocusEffect(useCallback(() => {
    function clear() {
      session.current++;
      pending.current = false;
      setBusy(false);
      setToken('');
      setState(undefined);
    }
    const subscription = AppState.addEventListener('change', (phase) => {
      clear();
      if (phase === 'active') void run(undefined, session.current);
    });
    void run(undefined, session.current);
    return () => { subscription.remove(); clear(); };
  }, [run]));

  const id = session.current;
  const save = (patch: Partial<ExternalAccess>) => state ? run({ ...state, ...patch }, id) : Promise.resolve();
  const confirm = (title: string, message: string, action: () => void) =>
    Alert.alert(title, message, [
      { text: t('common:action.cancel'), style: 'cancel' },
      { text: title, style: 'destructive', onPress: action },
    ]);
  const toggles = (['enabled', 'allow_read', 'allow_write'] as const).map((key) => ({
    key, label: t(`settings:external.${key}`), value: Boolean(state?.[key]),
    change: (value: boolean) => {
      const apply = () => void save({ [key]: value });
      if (key === 'enabled' && value && state?.listen.startsWith('0.0.0.0:')) {
        confirm(t('settings:external.enabled'), t('settings:external.warning'), apply);
      } else apply();
    },
  }));
  const listen = state?.listen ?? '';
  const host = listen.slice(0, listen.lastIndexOf(':'));
  const port = listen.slice(listen.lastIndexOf(':') + 1);
  const rows = [
    { key: 'host', title: t('settings:external.host'), detail: host, press: () => {
      Alert.alert(t('settings:external.host'), t('settings:external.warning'), [
        { text: '127.0.0.1', onPress: () => void save({ listen: '127.0.0.1:' + port }) },
        { text: '0.0.0.0', style: 'destructive', onPress: () => void save({ listen: '0.0.0.0:' + port }) },
        { text: t('common:action.cancel'), style: 'cancel' },
      ]);
    }},
    { key: 'port', title: t('settings:external.port'), detail: port, press: () => onEdit({
      id: 'external-port', title: t('settings:external.port'), value: port, numeric: true,
      save: async (value) => {
        if (!/^[1-9][0-9]{0,4}$/.test(value) || Number(value) > 65535) throw new Error(t('settings:external.invalid'));
        await save({ listen: host + ':' + value });
      },
    }) },
    { key: 'show', title: t(token ? 'settings:external.hide' : 'settings:external.show'),
      press: () => token ? setToken('') : void run('show', id) },
    { key: 'rotate', title: t('settings:external.rotate'), press: () =>
      confirm(t('settings:external.rotate'), t('settings:external.revoke'), () => void run('rotate', id)) },
  ];
  const status = failed ? 'error' : !state ? 'loading' : state.listen_error ? 'bind' :
    state.listening ? 'listening' : state.enabled ? 'paused' : 'off';
  return { toggles, rows, token, ready: Boolean(state) && !busy, status: t(`settings:external.${status}`),
    refresh: () => void run(state?.listen_error ? state : undefined, id) };
}
