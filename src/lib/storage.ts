/** A WebView can deny access to localStorage, even when reading the property. */
export function readPreference(key: string): string | null {
  try {
    return localStorage.getItem(key);
  } catch {
    return null;
  }
}

/** In-memory preferences still apply if the store is unavailable or full. */
export function writePreference(key: string, value: string): void {
  try {
    localStorage.setItem(key, value);
  } catch {}
}
