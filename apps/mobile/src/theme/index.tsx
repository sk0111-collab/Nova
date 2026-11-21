import { createContext, useContext, useMemo, type ReactNode } from 'react';
import { useColorScheme } from 'react-native';
import {
  darkTheme,
  lightTheme,
  radius,
  spacingTokens,
  typography,
  type ThemeTokens,
} from '@nova/ui-tokens';

export interface AppTheme extends ThemeTokens {
  spacing: typeof spacingTokens;
  radius: typeof radius;
  typography: typeof typography;
}

interface ThemeContextValue {
  theme: AppTheme;
  colorScheme: 'light' | 'dark' | null;
}

const ThemeContext = createContext<ThemeContextValue | null>(null);

export function ThemeProvider({ children }: { children: ReactNode }): React.JSX.Element {
  const colorScheme = useColorScheme();
  const tokens = colorScheme === 'dark' ? darkTheme : lightTheme;
  const theme = useMemo<AppTheme>(
    () => ({ ...tokens, spacing: spacingTokens, radius, typography }),
    [tokens],
  );
  const value = useMemo<ThemeContextValue>(() => ({ theme, colorScheme }), [theme, colorScheme]);

  return <ThemeContext.Provider value={value}>{children}</ThemeContext.Provider>;
}

export function useTheme(): AppTheme {
  const value = useContext(ThemeContext);
  if (!value) {
    throw new Error('useTheme must be used inside ThemeProvider');
  }
  return value.theme;
}
