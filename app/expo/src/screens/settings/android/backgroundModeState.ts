import type { RootModeProbeState } from '@/engine/nativeModule';
import type { BackgroundSyncStatus } from '@/engine/types';
import {
  getBackgroundClipboardSetupState,
  type BackgroundClipboardSetupIssue,
} from '@/utils/backgroundClipboardAccess';

export type BackgroundRuntimeMode = 'ordinary' | 'magisk';

export type BackgroundOverallTone = 'primary' | 'neutral' | 'error';

export type BackgroundOverallStatusKey =
  | 'disabled'
  | 'tempDisabled'
  | 'ordinaryReady'
  | 'ordinaryNeedsAuth'
  | 'magiskRunning'
  | 'magiskNeedsShizuku'
  | 'magiskSwitching'
  | 'magiskRecovering'
  | 'magiskAttention';

export type MagiskHealthKey =
  | 'not-detected'
  | 'ready-to-enable'
  | 'failed-enable'
  | 'running'
  | 'missing-shizuku'
  | 'failed-disable'
  | 'pending'
  | 'recovering'
  | 'blocked'
  | 'unavailable';

export interface BackgroundModeSummary {
  confirmedMode: BackgroundRuntimeMode;
  moduleDetected: boolean;
  magiskHealth: MagiskHealthKey;
  shizukuReady: boolean;
  shizukuIssue: BackgroundClipboardSetupIssue | null;
  canEnableMagisk: boolean;
  canReturnToOrdinary: boolean;
  requiresAttention: boolean;
  overallTone: BackgroundOverallTone;
  overallStatusKey: BackgroundOverallStatusKey;
}

/**
 * Derives the confirmed background runtime mode, Magisk prerequisite readiness,
 * and top-level live status purely from verifiable native status signals.
 */
export function resolveBackgroundModeSummary(
  status: BackgroundSyncStatus,
  rootProbeState: RootModeProbeState | null
): BackgroundModeSummary {
  const backgroundTasksEnabled = status.enabled && !status.temp_disabled;
  const clipSetup = getBackgroundClipboardSetupState(status.authorization);
  const shizukuSelected = status.clipboard_access_method === 'shizuku';
  const shizukuReady = shizukuSelected && clipSetup.status === 'ready';
  const shizukuIssue = shizukuSelected ? clipSetup.issue : null;

  const isMagiskConfirmed =
    rootProbeState === 'root' ||
    rootProbeState === 'failed-app' ||
    rootProbeState === 'pending' ||
    rootProbeState === 'recovering' ||
    rootProbeState === 'blocked' ||
    rootProbeState === 'unavailable';

  const moduleDetected = rootProbeState !== null;

  let magiskHealth: MagiskHealthKey = 'not-detected';
  if (rootProbeState === 'app') {
    magiskHealth = 'ready-to-enable';
  } else if (rootProbeState === 'failed-root') {
    magiskHealth = 'failed-enable';
  } else if (rootProbeState === 'root') {
    magiskHealth = shizukuReady ? 'running' : 'missing-shizuku';
  } else if (rootProbeState === 'failed-app') {
    magiskHealth = 'failed-disable';
  } else if (rootProbeState === 'pending') {
    magiskHealth = 'pending';
  } else if (rootProbeState === 'recovering') {
    magiskHealth = 'recovering';
  } else if (rootProbeState === 'blocked') {
    magiskHealth = 'blocked';
  } else if (rootProbeState === 'unavailable') {
    magiskHealth = 'unavailable';
  }

  const confirmedMode: BackgroundRuntimeMode = isMagiskConfirmed ? 'magisk' : 'ordinary';
  const canEnableMagisk =
    (rootProbeState === 'app' || rootProbeState === 'failed-root') && shizukuReady;
  const canReturnToOrdinary =
    rootProbeState === 'root' ||
    rootProbeState === 'failed-app' ||
    rootProbeState === 'unavailable' ||
    rootProbeState === 'blocked';

  const requiresAttention =
    magiskHealth === 'missing-shizuku' ||
    magiskHealth === 'failed-disable' ||
    magiskHealth === 'blocked' ||
    magiskHealth === 'unavailable';

  let overallTone: BackgroundOverallTone = 'neutral';
  let overallStatusKey: BackgroundOverallStatusKey = 'disabled';

  if (status.temp_disabled) {
    overallTone = 'neutral';
    overallStatusKey = 'tempDisabled';
  } else if (!backgroundTasksEnabled) {
    overallTone = 'neutral';
    overallStatusKey = 'disabled';
  } else if (confirmedMode === 'magisk') {
    if (magiskHealth === 'running') {
      overallTone = 'primary';
      overallStatusKey = 'magiskRunning';
    } else if (magiskHealth === 'pending') {
      overallTone = 'neutral';
      overallStatusKey = 'magiskSwitching';
    } else if (magiskHealth === 'recovering') {
      overallTone = 'neutral';
      overallStatusKey = 'magiskRecovering';
    } else if (magiskHealth === 'missing-shizuku') {
      overallTone = 'primary';
      overallStatusKey = 'magiskNeedsShizuku';
    } else {
      overallTone = 'error';
      overallStatusKey = 'magiskAttention';
    }
  } else if (clipSetup.status === 'action-required') {
    overallTone = 'primary';
    overallStatusKey = 'ordinaryNeedsAuth';
  } else {
    overallTone = 'primary';
    overallStatusKey = 'ordinaryReady';
  }

  return {
    confirmedMode,
    moduleDetected,
    magiskHealth,
    shizukuReady,
    shizukuIssue,
    canEnableMagisk,
    canReturnToOrdinary,
    requiresAttention,
    overallTone,
    overallStatusKey,
  };
}
