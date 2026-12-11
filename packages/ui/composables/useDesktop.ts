import type {
  DesktopHotkeysBridge,
  DesktopHotkeysPayload,
  DesktopSettingsBridge,
  DesktopShellSettingsPayload,
  DesktopWindowControlsBridge,
} from '~/types/global'

// Window-control / desktop-shell surfaces exposed by the desktop preload
// bridge (types live in ~/types/global). On the web (no bridge) callers get
// safe no-ops, so the title bar never has to branch on "is there a bridge"
// — only on platform.
export type DesktopWindowControls = DesktopWindowControlsBridge
export type DesktopShellSettings = DesktopShellSettingsPayload
export type {
  DesktopHotkeysBridge,
  DesktopHotkeysPayload,
  DesktopSettingsBridge,
}

const NOOP_CONTROLS: DesktopWindowControls = {
  minimize: () => {},
  toggleMaximize: () => {},
  close: () => {},
  isMaximized: () => Promise.resolve(false),
  onMaximizeChange: () => () => {},
}

/**
 * Detect the Electron desktop shell and expose its window-control bridge. Reads
 * the static `window.metacubexd` object the preload injects (see
 * the desktop shell preload). SSR / web build: no bridge → isDesktop
 * false and no-op controls. Any missing bridge method falls back to a no-op so
 * an older/partial preload can't throw at the call site.
 */
export function useDesktop() {
  const bridge = typeof window !== 'undefined' ? window.metacubexd : undefined

  const isDesktop = bridge?.isDesktop === true
  const platform = bridge?.platform ?? null
  const isMac = platform === 'darwin'

  const windowControls: DesktopWindowControls = {
    ...NOOP_CONTROLS,
    ...(bridge?.window ?? {}),
  }

  const settings = bridge?.settings ?? null
  const hotkeys = bridge?.hotkeys ?? null

  return { isDesktop, platform, isMac, windowControls, settings, hotkeys }
}
