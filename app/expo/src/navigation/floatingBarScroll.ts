// Keep the same hysteresis in points / dp on both platforms.
export function floatingBarMinimized(y: number, previousY: number): boolean | undefined {
  if (y <= 18 || y - previousY < -8) return false;
  if (y > 44 && y - previousY > 4) return true;
  return undefined;
}
