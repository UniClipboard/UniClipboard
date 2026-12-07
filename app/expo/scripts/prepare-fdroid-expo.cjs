const { execFileSync } = require('node:child_process');
const { readFileSync, rmSync, writeFileSync } = require('node:fs');
const { dirname, join, resolve, sep } = require('node:path');

const nodeModules = resolve(__dirname, '../node_modules');
const autolinker = join(nodeModules, 'expo-modules-autolinking/bin/expo-modules-autolinking.js');
const { modules } = JSON.parse(execFileSync(process.execPath, [
  autolinker, 'resolve', '--platform', 'android', '--json',
], { cwd: dirname(nodeModules), encoding: 'utf8' }));

// Resolve the SDK's Android packages from source. Their npm-local repositories
// contain precompiled AARs and are unused after the publication is removed.
for (const { projects } of modules) {
  for (const { sourceDir, publication } of projects) {
    if (!publication) continue;
    const packageRoot = dirname(sourceDir);
    if (!packageRoot.startsWith(`${nodeModules}${sep}`) || publication.repository !== 'local-maven-repo') {
      throw new Error(`Unexpected Expo publication in ${sourceDir}`);
    }
    const configFile = join(packageRoot, 'expo-module.config.json');
    const config = JSON.parse(readFileSync(configFile, 'utf8'));
    if (!config.android?.publication) throw new Error(`Missing publication in ${configFile}`);
    delete config.android.publication;
    writeFileSync(configFile, `${JSON.stringify(config, null, 2)}\n`);
    rmSync(join(packageRoot, publication.repository), { recursive: true, force: true });
  }
}
