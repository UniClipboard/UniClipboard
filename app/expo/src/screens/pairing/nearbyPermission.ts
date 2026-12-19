import { Linking } from 'react-native';

export const NEARBY_PLATFORM_COPY = {
  // Engine denial on iOS also covers missing links and discovery startup failures.
  treatDeniedAsUnavailable: true,
  deniedHintKey: 'nearbyDeniedHintIos',
  deniedActionKey: 'nearbyDeniedActionIos',
  unavailableHintKey: 'nearbyUnavailableHint',
  duplicateBannerKey: 'nearbyDuplicateBanner',
} as const;

// iOS presents the local network prompt on first network use.
export async function allowNearby(): Promise<boolean | null> {
  return true;
}

export async function requestNearbyPermission(): Promise<boolean> {
  await Linking.openSettings();
  return false;
}
