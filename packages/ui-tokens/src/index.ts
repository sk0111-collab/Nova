/**
 * Nova design tokens (NOVA_BUILD_SPEC.md Section 12.1).
 * Consumed as CSS variables by web/admin and as a typed object by mobile.
 */

export interface ThemeTokens {
  bg: string;
  surface: string;
  ink: string;
  muted: string;
  line: string;
  accent: string;
  bubbleMine: string;
  bubbleTheirs: string;
  success: string;
  danger: string;
}

export const lightTheme: ThemeTokens = {
  bg: '#F6F7FB',
  surface: '#FFFFFF',
  ink: '#14161F',
  muted: '#667085',
  line: '#E3E6EF',
  accent: '#5B5BF0',
  bubbleMine: '#5B5BF0',
  bubbleTheirs: '#ECEEFA',
  success: '#12A150',
  danger: '#D92D20',
};

export const darkTheme: ThemeTokens = {
  bg: '#0E1017',
  surface: '#171A24',
  ink: '#EEF0F7',
  muted: '#98A2B3',
  line: '#2A2F3D',
  accent: '#8083FF',
  bubbleMine: '#4A4DE0',
  bubbleTheirs: '#232838',
  success: '#32D583',
  danger: '#F97066',
};

/** Spacing scale in px (4/8/12/16/24/32). */
export const spacing = [4, 8, 12, 16, 24, 32] as const;
export const spacingTokens = {
  xs: spacing[0],
  sm: spacing[1],
  md: spacing[2],
  lg: spacing[3],
  xl: spacing[4],
  xxl: spacing[5],
} as const;

/** Corner radii in px. */
export const radius = {
  control: 10,
  card: 14,
  pill: 99,
} as const;

export const typography = {
  fontFamily: '-apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, Helvetica, Arial, sans-serif',
  bodySize: 15,
  bodyLineHeight: 1.5,
} as const;

/** CSS custom properties shared by the web and admin apps. */
export const cssVariables: Readonly<Record<`--${string}`, string>> = {
  '--bg': lightTheme.bg,
  '--surface': lightTheme.surface,
  '--ink': lightTheme.ink,
  '--muted': lightTheme.muted,
  '--line': lightTheme.line,
  '--accent': lightTheme.accent,
  '--bubble-mine': lightTheme.bubbleMine,
  '--bubble-theirs': lightTheme.bubbleTheirs,
  '--success': lightTheme.success,
  '--danger': lightTheme.danger,
  '--radius-control': `${radius.control}px`,
  '--radius-card': `${radius.card}px`,
  '--radius-pill': `${radius.pill}px`,
  '--space-1': `${spacing[0]}px`,
  '--space-2': `${spacing[1]}px`,
  '--space-3': `${spacing[2]}px`,
  '--space-4': `${spacing[3]}px`,
  '--space-6': `${spacing[4]}px`,
  '--space-8': `${spacing[5]}px`,
};
