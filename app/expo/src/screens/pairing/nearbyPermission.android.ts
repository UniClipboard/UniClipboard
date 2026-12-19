import { Linking, PermissionsAndroid, Platform, type Permission } from 'react-native';

export const NEARBY_PLATFORM_COPY = {
  treatDeniedAsUnavailable: false,
  deniedHintKey: 'nearbyDeniedHintAndroid',
  deniedActionKey: 'nearbyDeniedAction',
  unavailableHintKey: 'nearbyUnavailableHintAndroid',
  duplicateBannerKey: 'nearbyDuplicateBannerAndroid',
} as const;

export async function allowNearby(): Promise<boolean | null> {
  if (Number(Platform.Version) < 34) return null;
  if (Number(Platform.Version) < 37) return true;
  // RN 0.86 does not yet include this API 37 permission in its string union.
  const permission = 'android.permission.ACCESS_LOCAL_NETWORK' as Permission;
  if (await PermissionsAndroid.check(permission)) return true;
  return (await PermissionsAndroid.request(permission)) === PermissionsAndroid.RESULTS.GRANTED;
}

export async function requestNearbyPermission(): Promise<boolean> {
  const granted = await allowNearby();
  if (granted === true) return true;
  await Linking.openSettings();
  return false;
}
