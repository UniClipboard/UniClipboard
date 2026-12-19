import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { afterAll, afterEach, beforeAll, test } from '@e2e-dev/mobile';
import { expect, secrets } from 'e2e';
import clipboardFixture from '../../app/expo/e2e/flows/ios-clipboard-fixture.mjs';
import { androidFixtureAccess, shell } from './device.mjs';

const REPO_ROOT = path.resolve(import.meta.dirname, '..', '..');
const TMP_BASE = process.platform === 'darwin' ? '/private/tmp' : os.tmpdir();
const { E2E_PLATFORM: platform, E2E_DEVICE: deviceId } = process.env;
const BUNDLE_ID = shell[platform];
const android = platform === 'android';
let workspace;
let fixtureBin;
let sandbox;
let asShellApp;
let appOpen = false;

// Use the same localized result strings as the native build. A partial result
// must never pass through the complete branch just because it has an Enter CTA.
const locales = path.join(REPO_ROOT, 'app/expo/src/i18n/locales');
function localized(file, select) {
  const labels = fs.readdirSync(locales, { withFileTypes: true })
    .filter((entry) => entry.isDirectory())
    .map(({ name }) => select(JSON.parse(fs.readFileSync(path.join(locales, name, file), 'utf8'))))
    .filter(Boolean);
  return new RegExp(`^(?:${labels.map((label) => label.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')).join('|')})$`);
}

function migrationLabel(key) {
  return localized('settingsStorage.json', ({ migration }) => migration[key]);
}

beforeAll(async ({ device }) => {
  const bound = device.unstable_raw;
  if (!deviceId || platform !== bound.platform || deviceId !== bound.deviceId) {
    throw new Error('E2E_PLATFORM and E2E_DEVICE must match the bound simulator UDID or emulator serial');
  }
  if (android) asShellApp = androidFixtureAccess(deviceId);
  workspace = fs.realpathSync(fs.mkdtempSync(path.join(TMP_BASE, 'unic-v1-')));
  fixtureBin = path.join(workspace, 'v1fixturegen');
  execFileSync('go', ['build', '-mod=readonly', '-o', fixtureBin, './e2e/mobile/cmd/v1fixturegen'], {
    cwd: REPO_ROOT,
    env: { ...process.env, TMPDIR: TMP_BASE },
  });
});

afterEach(async ({ device }) => {
  if (appOpen) await closeScenario(device);
  if (sandbox) {
    asShellApp(['rm', '-rf', sandbox]);
    sandbox = undefined;
  }
});

afterAll(() => {
  if (workspace) fs.rmSync(workspace, { recursive: true, force: true });
});

function prepareScenario(variant) {
  const root = fs.mkdtempSync(path.join(workspace, `${variant}-`));
  const fixture = JSON.parse(execFileSync(fixtureBin, [
    '-mode', 'generate', '-variant', variant, '-out', path.join(root, 'source'),
  ], { encoding: 'utf8' }));

  let appRoot = root;
  if (android) {
    const base = `/data/data/${BUNDLE_ID}/files`;
    const dir = `${base}/${path.basename(workspace)}-${path.basename(root)}`;
    asShellApp(['mkdir', '-p', base]);
    asShellApp(['mkdir', dir]);
    sandbox = dir; // Only remove a directory this attempt created.
    appRoot = asShellApp(['readlink', '-f', dir]).trim();
    if (appRoot !== dir) throw new Error('Unexpected app sandbox');
    const input = execFileSync('tar', ['-cf', '-', '-C', root, 'source'], {
      env: { ...process.env, COPYFILE_DISABLE: '1' },
    });
    asShellApp(['tar', '--no-same-owner', '-xf', '-', '-C', dir], { input });
    asShellApp(['mkdir', `${dir}/target`, `${dir}/cache`]);
  } else {
    for (const name of ['target', 'cache']) fs.mkdirSync(path.join(root, name), { mode: 0o700 });
  }
  const launchArguments = {
    UNIC_MOBILE_DATA_DIR: `${appRoot}/target`,
    UNIC_MOBILE_CACHE_DIR: `${appRoot}/cache`,
    UNIC_MOBILE_V1_DIR: `${appRoot}/source`,
  };
  return { root, fixture, launchArguments };
}

async function openScenario(device, scenario) {
  await device.openApp(BUNDLE_ID, { relaunch: true, launchArguments: scenario.launchArguments });
  appOpen = true;
}

async function closeScenario(device) {
  await device.closeApp();
  appOpen = false;
}

// Legacy Expo databases take precedence over the vault. Fail before import if
// the launcher provided a contaminated sandbox or lost the launch arguments.
function checkDetectedSource({ root, launchArguments }, clean) {
  const marker = android
    ? asShellApp(['cat', `${sandbox}/target/mobile-setup.json`])
    : fs.readFileSync(path.join(root, 'target/mobile-setup.json'), 'utf8');
  const { complete, source, source_kind: kind } = JSON.parse(marker);
  const validSource = clean
    ? !source && !kind
    : kind === 'v1_vault' && source === launchArguments.UNIC_MOBILE_V1_DIR;
  if (complete !== false || !validSource) {
    throw new Error('Unexpected initial setup state or source');
  }
}

function detachSource({ root }) {
  // Preserve the original bytes for the hash check, but make the launch path
  // unavailable before the cold start, including on the emulator itself.
  if (android) asShellApp(['mv', `${sandbox}/source`, `${sandbox}/detached`]);
  else fs.renameSync(path.join(root, 'source'), path.join(root, 'detached'));
}

function verifyScenario({ root, fixture, launchArguments }, expectedCount) {
  if (android) {
    const input = asShellApp(['tar', '-cf', '-', '-C', sandbox, 'target', 'detached'], {
      encoding: 'buffer', maxBuffer: 64 * 1024 * 1024,
    });
    execFileSync('tar', ['-xf', '-', '-C', root], { input });
  }

  const args = ['-mode', 'verify', '-target', path.join(root, 'target'), '-expected-count', String(expectedCount)];
  if (expectedCount > 0) {
    const relativeDB = path.relative(fixture.sourceDir, fixture.dbPath);
    args.push(
      '-source', launchArguments.UNIC_MOBILE_V1_DIR,
      '-source-db', path.join(root, 'detached', relativeDB),
      '-source-sha', fixture.sourceDbSha256,
    );
  }
  const verified = JSON.parse(execFileSync(fixtureBin, args, { encoding: 'utf8' }));
  expect(verified.ok).toBe(true);
  expect(verified.sourceVerified).toBe(expectedCount > 0);
  expect(verified.verifiedCount).toBe(expectedCount);
}

async function tap(screen, id) {
  const button = screen.getByTestId(id);
  await expect(button).toBeVisible({ timeout: 45_000 });
  await button.tap();
}

async function submitPassphrase(device, screen, passphrase) {
  const input = screen.getByTestId('setup-passphrase-input');
  await expect(input).toBeVisible({ timeout: 30_000 });
  await input.clear();
  await input.fill(passphrase);
  const submit = screen.getByTestId('setup-submit-passphrase');
  if (!(await submit.isVisible())) await device.dismissKeyboard();
  await expect(submit).toBeEnabled();
  await submit.tap();
}

async function migrate({ app, device, screen }, scenario, partial) {
  await expect(screen.getByTestId('setup-welcome-title')).toHaveText(
    migrationLabel('detectedShortTitle'), { timeout: 85_000 },
  );
  checkDetectedSource(scenario, false);
  await tap(screen, 'setup-start-migration');
  if (!partial) {
    await submitPassphrase(device, screen, secrets.get('WRONG_PASSPHRASE'));
    await expect(screen.getByTestId('setup-auth-error')).toHaveText(migrationLabel('unlockFailed'));
  }
  await submitPassphrase(device, screen, secrets.get('V1_PASSPHRASE'));
  await expect(screen.getByTestId('setup-result-title')).toHaveText(
    migrationLabel(partial ? 'partial' : 'done'), { timeout: 60_000 },
  );
  await app.screenshot(partial ? 'v1-partial-result' : 'v1-complete-result');
  if (partial) {
    await expect(screen.getByTestId('setup-retry-partial')).toBeVisible();
    await expect(screen.getByTestId('setup-enter-history')).toBeHidden();
    await expect(screen.getByText(migrationLabel('verified'))).toBeHidden();
    await tap(screen, 'setup-enter-after-partial');
  } else {
    await expect(screen.getByText(migrationLabel('verified'))).toBeVisible();
    await tap(screen, 'setup-enter-history');
  }
}

async function assertHistory(screen, clean) {
  await expect(screen.getByTestId(android ? 'main-tab-Preferences' : 'home-add-menu'))
    .toBeVisible({ timeout: 85_000 });
  const text = clean ? localized('home.json', ({ empty }) => empty.online.title) : /fixture text|recovered/;
  await expect(screen.getByText(text).first()).toBeVisible({ timeout: 30_000 });
  await expect(screen.getByTestId('setup-start-migration')).toBeHidden();
  await expect(screen.getByTestId('setup-start-clean')).toBeHidden();
  await expect(screen.getByTestId('onboarding-telemetry-decline')).toBeHidden();
}

async function runScenario({ app, device, screen }, variant, expectedCount) {
  const clean = variant === 'empty';
  const scenario = await test.step('Prepare isolated v1, data and cache directories', () => prepareScenario(variant));
  if (!android) {
    appOpen = true;
    await clipboardFixture({ device, expect, id: key => screen.getByTestId(key),
      text: pattern => screen.getByText(pattern).first() }, 'clipboard-fixture-clear');
  }

  await openScenario(device, scenario);
  if (clean) {
    await expect(screen.getByTestId('setup-start-clean')).toBeVisible({ timeout: 85_000 });
    checkDetectedSource(scenario, true);
    await screen.getByTestId('setup-start-clean').tap();
    const decline = screen.getByTestId('onboarding-telemetry-decline');
    await expect(decline).toBeVisible({ timeout: 20_000 });
    await app.screenshot('v1-clean-telemetry');
    await decline.tap();
  } else {
    await migrate({ app, device, screen }, scenario, variant === 'partial');
  }
  await assertHistory(screen, clean);
  await closeScenario(device);

  await test.step('Cold start without the v1 source and bypass setup', async () => {
    detachSource(scenario);
    await openScenario(device, scenario);
    await assertHistory(screen, clean);
    await app.screenshot(`v1-${variant}-restart`);
    await closeScenario(device);
  });
  await test.step(`Verify setup marker and ${expectedCount} persisted records independently`, () => {
    verifyScenario(scenario, expectedCount);
  });
}

test('complete v1 migration: passphrase error recovery, verification, live history, restart bypass, and byte-level integrity',
  async ({ app, device, screen }) => runScenario({ app, device, screen }, 'complete', 5));

test('partial v1 migration: reports partial honestly without blocking entry to live history',
  async ({ app, device, screen }) => runScenario({ app, device, screen }, 'partial', 4));

test('clean fresh install: enters live history with zero blocking',
  async ({ app, device, screen }) => runScenario({ app, device, screen }, 'empty', 0));
