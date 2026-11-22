import { createPreferences, HIDE_PREVIEWS_KEY } from './preferences';

describe('preferences', () => {
  function setup() {
    const values = new Map<string, string>();
    return {
      values,
      prefs: createPreferences({
        get: async (key) => values.get(key) ?? null,
        set: async (key, value) => {
          values.set(key, value);
        },
      }),
    };
  }

  it('defaults to showing previews and persists the hide toggle', async () => {
    const { prefs, values } = setup();
    await expect(prefs.hidePreviews()).resolves.toBe(false);

    await prefs.setHidePreviews(true);
    await expect(prefs.hidePreviews()).resolves.toBe(true);
    expect(values.get(HIDE_PREVIEWS_KEY)).toBe('1');

    await prefs.setHidePreviews(false);
    await expect(prefs.hidePreviews()).resolves.toBe(false);
  });
});
