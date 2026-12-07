import { ref } from 'vue'

export type ThemeMode = 'system' | 'light' | 'dark'

const STORAGE_KEY = 'gemsnote:theme'
// Browser chrome colour (mobile address bar / PWA toolbar) per effective theme.
const CHROME_COLORS: Record<'light' | 'dark', string> = { light: '#22303d', dark: '#0d1216' }

const media = typeof window !== 'undefined' ? window.matchMedia('(prefers-color-scheme: dark)') : null

function stored(): ThemeMode {
  try {
    const value = localStorage.getItem(STORAGE_KEY)
    if (value === 'light' || value === 'dark' || value === 'system') return value
  } catch {}
  return 'system'
}

export const themeMode = ref<ThemeMode>(stored())

export function effectiveTheme(): 'light' | 'dark' {
  if (themeMode.value === 'system') return media?.matches ? 'dark' : 'light'
  return themeMode.value
}

/** Reflect the effective theme on <html> and the browser chrome colour. */
export function applyTheme() {
  const dark = effectiveTheme() === 'dark'
  const root = document.documentElement
  root.dataset.theme = themeMode.value
  if (dark) root.dataset.dark = ''
  else delete root.dataset.dark
  const meta = document.querySelector('meta[name="theme-color"]')
  meta?.setAttribute('content', dark ? CHROME_COLORS.dark : CHROME_COLORS.light)
}

export function setThemeMode(mode: ThemeMode) {
  themeMode.value = mode
  try {
    localStorage.setItem(STORAGE_KEY, mode)
  } catch {}
  applyTheme()
}

if (media) {
  media.addEventListener('change', () => {
    if (themeMode.value === 'system') applyTheme()
  })
}

applyTheme()
