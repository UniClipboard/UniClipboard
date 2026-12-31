/**
 * Radius tokens
 * Corner radii
 * 用法:style={{ borderRadius: radius.lg, borderCurve: 'continuous' }}
 */

export const radius = {
  none: 0,
  xs: 4,
  sm: 8,
  md: 10,
  base: 12,
  lg: 14,
  xl: 18,
  xxl: 24,
  pill: 999,
} as const;

export type RadiusToken = keyof typeof radius;
export type Radius = typeof radius;
