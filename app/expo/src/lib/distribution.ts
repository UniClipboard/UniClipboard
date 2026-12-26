/** Set by the F-Droid Android build before Expo prebuild and bundling. */
export const isFdroidBuild = process.env.EXPO_PUBLIC_UNIC_FDROID === '1';

export const storeManagesUpdates = isFdroidBuild || process.env.EXPO_PUBLIC_UNIC_PLAY === '1';
