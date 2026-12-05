import type { AutoSwitchGroupConfig } from '~/types/control'
// packages/ui/composables/useAutoSwitch.ts
import { toast } from 'vue-sonner'
import { useControlApi } from './useControlApi'
import { useControlInfo } from './useControlInfo'

// `useI18n` is auto-imported by @nuxtjs/i18n (no explicit import). In unit
// tests it is provided as a global stub via test/setup.ts.
declare function useI18n(): { t: (key: string, named?: object) => string }

// Per-group keyword auto-switch (capability-gated 'autoswitch'). The
// keyword is the group's find-box text and the protocols are the
// group's protocol-filter selection: when a group is enabled, the
// agent renders it as a url-test group over only the members
// matching both — the kernel's automatic selection then runs inside
// the same subset the dashboard's filters show. State is a
// module-level singleton, loaded once from the agent; the find
// boxes and protocol popups are seeded from it so the saved values
// are what the controls show.
const groups = ref<Record<string, AutoSwitchGroupConfig>>({})
const loaded = ref(false)
let loadRequested = false
let saveTimer: ReturnType<typeof setTimeout> | null = null
let protoTimer: ReturnType<typeof setTimeout> | null = null

export function useAutoSwitch() {
  const { hasFeature, features } = useControlInfo()
  const api = useControlApi()
  const configStore = useConfigStore()
  const { t } = useI18n()

  const available = computed(() => hasFeature('autoswitch'))

  async function load() {
    try {
      const cfg = await api.getAutoSwitch()
      groups.value = cfg.groups ?? {}
      loaded.value = true
      // Seed each group's find box with its saved keyword when the
      // box is still empty — the find box IS the keyword editor, so
      // it should show the keyword that is in effect. Same for the
      // protocol popup: seed the group's filter from the saved
      // protocols when nothing is selected locally yet.
      for (const [name, g] of Object.entries(groups.value)) {
        if (g.keyword && !configStore.proxyGroupSearchQueries[name]) {
          configStore.proxyGroupSearchQueries[name] = g.keyword
        }
        if (
          g.protocols?.length &&
          !configStore.proxyGroupFilterOptions[name]?.length
        ) {
          configStore.proxyGroupFilterOptions = {
            ...configStore.proxyGroupFilterOptions,
            [name]: [...g.protocols],
          }
        }
      }
    } catch {
      // Agent unreachable: stay unloaded; the UI stays hidden behind
      // the capability gate.
    }
  }

  function init() {
    if (loadRequested) return
    if (available.value) {
      loadRequested = true
      void load()
      return
    }
    // The capability probe is async; on a hard reload it may not
    // have settled when the proxies page mounts (the same race the
    // TUN panel had). Load as soon as the feature appears.
    const stop = watch(features, (f) => {
      if (f.includes('autoswitch')) {
        loadRequested = true
        stop()
        void load()
      }
    })
  }

  async function save() {
    try {
      const saved = await api.setAutoSwitch({ groups: { ...groups.value } })
      groups.value = saved.groups ?? {}
    } catch {
      toast.error(t('autoSwitchSaveFailed'))
    }
  }

  // Set (or clear) one group's entry and persist immediately.
  // Entries with an empty keyword, no protocols and the switch off
  // carry no information and are dropped, mirroring the agent's own
  // cleanup.
  function setGroup(name: string, entry: AutoSwitchGroupConfig) {
    if (
      entry.keyword.trim() === '' &&
      !entry.enabled &&
      !entry.protocols?.length
    ) {
      delete groups.value[name]
    } else {
      groups.value[name] = {
        keyword: entry.keyword,
        enabled: entry.enabled,
        ...(entry.protocols?.length
          ? { protocols: [...entry.protocols] }
          : {}),
      }
    }
    void save()
  }

  // Keyword edits from a find box: debounced, and only for groups
  // that already have a saved entry — typing in an untouched group
  // stays a purely local filter with no agent traffic.
  function syncKeyword(name: string, keyword: string) {
    if (!loaded.value) return
    const cur = groups.value[name]
    if (!cur || cur.keyword === keyword) return
    if (saveTimer) clearTimeout(saveTimer)
    saveTimer = setTimeout(() => {
      const latest = groups.value[name]
      if (latest) {
        setGroup(name, {
          keyword,
          enabled: latest.enabled,
          protocols: latest.protocols,
        })
      }
    }, 800)
  }

  // Protocol popup edits: same contract as syncKeyword — debounced,
  // only for groups with a saved entry (which is exactly the groups
  // whose automatic selection is, or was, switched on; for groups
  // without an entry the protocol filter stays a local display
  // filter and never reaches the kernel).
  function syncProtocols(name: string, protocols: string[]) {
    if (!loaded.value) return
    const cur = groups.value[name]
    if (!cur) return
    const curProtocols = cur.protocols ?? []
    if (
      curProtocols.length === protocols.length &&
      curProtocols.every((p, i) => p === protocols[i])
    ) {
      return
    }
    if (protoTimer) clearTimeout(protoTimer)
    protoTimer = setTimeout(() => {
      const latest = groups.value[name]
      if (latest) {
        setGroup(name, {
          keyword: latest.keyword,
          enabled: latest.enabled,
          protocols,
        })
      }
    }, 800)
  }

  const entryFor = (name: string) => groups.value[name]

  return {
    groups,
    loaded,
    available,
    init,
    setGroup,
    syncKeyword,
    syncProtocols,
    entryFor,
  }
}
