const { getDefaultConfig } = require('expo/metro-config');
const path = require('path');
const config = getDefaultConfig(__dirname);
config.watchFolders = [...config.watchFolders, path.resolve(__dirname, '../mobile/locales')];
const shims = {
  '@expo/ui/jetpack-compose': 'expo-ui-jetpack-compose.tsx',
  '@expo/ui/jetpack-compose/modifiers': 'expo-ui-jetpack-compose-modifiers.ts',
};
const demoLoaderPath = path.resolve(__dirname, 'src/engine/demoRuntimeLoader.ts');
const demoLoaderProdPath = path.resolve(__dirname, 'src/engine/demoRuntimeLoader.prod.ts');

config.resolver.resolveRequest = (context, name, platform) => {
  if (platform === 'ios' && shims[name]) return { type: 'sourceFile', filePath: path.resolve(__dirname, 'ios-shims', shims[name]) };
  const resolved = context.resolveRequest(context, name, platform);
  if (
    process.env.UNIC_MOBILE_VARIANT === 'production' &&
    resolved.type === 'sourceFile' &&
    path.resolve(resolved.filePath) === demoLoaderPath
  ) {
    return {
      type: 'sourceFile',
      filePath: demoLoaderProdPath,
    };
  }
  return resolved;
};
module.exports = config;
