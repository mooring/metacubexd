<script setup lang="ts">
import type { ReleaseInfo } from '~/types'
import type { UIUpdateStatus } from '~/types/control'
import {
  arrow,
  autoUpdate,
  flip,
  offset,
  shift,
  useFloating,
} from '@floating-ui/vue'
import { IconInfoCircle } from '@tabler/icons-vue'
import { toast } from 'vue-sonner'
import {
  backendReleaseAPI,
  fetchBackendReleasesAPI,
  fetchFrontendReleasesAPI,
  frontendReleaseAPI,
  useConfigActions,
} from '~/composables/useApi'
import { useControlApi } from '~/composables/useControlApi'
import { useControlInfo } from '~/composables/useControlInfo'
import { useVersionQuery } from '~/composables/useQueries'
import { controlErrorMessage } from '~/utils/controlError'
import { updateDashboardServiceWorker } from '~/utils/dashboardUpdate'
import {
  effectiveFrontendUpdateAvailable,
  effectiveUpdateAvailable,
  uiUpdateBadgeState,
  uiUpdateVersionsLabel,
} from '~/utils/versionUpgrade'

interface Props {
  frontendVersion?: string
  backendVersion?: string
  collapsed?: boolean
  // Side-by-side badges on mobile, stacked from sm up — for page headers like
  // /config where the default one-per-row grid renders as two full-width slabs.
  horizontal?: boolean
}

const props = withDefaults(defineProps<Props>(), {
  frontendVersion: '',
  backendVersion: '',
  collapsed: false,
  horizontal: false,
})

// Get versions from runtime config and queries if not provided
const runtimeConfig = useRuntimeConfig()
const { data: queryBackendVersion } = useVersionQuery()

const actualFrontendVersion = computed(
  () =>
    props.frontendVersion || `v${runtimeConfig.public.appVersion || '0.0.0'}`,
)
const actualBackendVersion = computed(
  () => props.backendVersion || queryBackendVersion.value || '',
)

// Use config actions composable for upgrade functions
const configActions = useConfigActions()

const frontendRelease = ref<{
  isUpdateAvailable: boolean
  changelog?: string
}>()
const backendRelease = ref<{ isUpdateAvailable: boolean; changelog?: string }>()

const frontendReleases = ref<ReleaseInfo[]>([])
const backendReleases = ref<ReleaseInfo[]>([])

const isLoadingFrontendReleases = ref(true)
const isLoadingBackendReleases = ref(true)

// Computed for loading states
const agentUpgradingUI = ref(false)
const upgradingUI = computed(
  () => configActions.upgradingUI.value || agentUpgradingUI.value,
)
const upgradingBackend = computed(() => configActions.upgradingBackend.value)

// Floating UI for frontend tooltip
const frontendReference = ref<HTMLElement | null>(null)
const frontendFloating = ref<HTMLElement | null>(null)
const frontendArrow = ref<HTMLElement | null>(null)
const isFrontendTooltipOpen = ref(false)

const {
  floatingStyles: frontendFloatingStyles,
  middlewareData: frontendMiddlewareData,
  placement: frontendPlacement,
} = useFloating(frontendReference, frontendFloating, {
  placement: 'top',
  middleware: [
    offset(10),
    flip(),
    shift({ padding: 8 }),
    arrow({ element: frontendArrow }),
  ],
  whileElementsMounted: autoUpdate,
})

// Floating UI for backend tooltip
const backendReference = ref<HTMLElement | null>(null)
const backendFloating = ref<HTMLElement | null>(null)
const backendArrow = ref<HTMLElement | null>(null)
const isBackendTooltipOpen = ref(false)

const {
  floatingStyles: backendFloatingStyles,
  middlewareData: backendMiddlewareData,
  placement: backendPlacement,
} = useFloating(backendReference, backendFloating, {
  placement: 'top',
  middleware: [
    offset(10),
    flip(),
    shift({ padding: 8 }),
    arrow({ element: backendArrow }),
  ],
  whileElementsMounted: autoUpdate,
})

// Arrow positioning helper
function getArrowStyles(
  middlewareData: { arrow?: { x?: number; y?: number } },
  placement: string,
) {
  const arrowData = middlewareData.arrow
  const side = placement.split('-')[0] || 'top'

  const staticSide: Record<string, string> = {
    top: 'bottom',
    right: 'left',
    bottom: 'top',
    left: 'right',
  }

  const sideKey = staticSide[side] || 'bottom'

  return {
    left: arrowData?.x != null ? `${arrowData.x}px` : '',
    top: arrowData?.y != null ? `${arrowData.y}px` : '',
    [sideKey]: '-4px',
  }
}

const frontendArrowStyles = computed(() =>
  getArrowStyles(frontendMiddlewareData.value, frontendPlacement.value),
)

const backendArrowStyles = computed(() =>
  getArrowStyles(backendMiddlewareData.value, backendPlacement.value),
)

// Hover timeout handlers
let frontendOpenTimeout: ReturnType<typeof setTimeout> | null = null
let frontendCloseTimeout: ReturnType<typeof setTimeout> | null = null
let backendOpenTimeout: ReturnType<typeof setTimeout> | null = null
let backendCloseTimeout: ReturnType<typeof setTimeout> | null = null

function clearFrontendTimeouts() {
  if (frontendOpenTimeout) {
    clearTimeout(frontendOpenTimeout)
    frontendOpenTimeout = null
  }
  if (frontendCloseTimeout) {
    clearTimeout(frontendCloseTimeout)
    frontendCloseTimeout = null
  }
}

function clearBackendTimeouts() {
  if (backendOpenTimeout) {
    clearTimeout(backendOpenTimeout)
    backendOpenTimeout = null
  }
  if (backendCloseTimeout) {
    clearTimeout(backendCloseTimeout)
    backendCloseTimeout = null
  }
}

function onFrontendMouseEnter() {
  clearFrontendTimeouts()
  frontendOpenTimeout = setTimeout(() => {
    isFrontendTooltipOpen.value = true
  }, 200)
}

function onFrontendMouseLeave() {
  clearFrontendTimeouts()
  frontendCloseTimeout = setTimeout(() => {
    isFrontendTooltipOpen.value = false
  }, 100)
}

function onFrontendTooltipMouseEnter() {
  clearFrontendTimeouts()
}

function onFrontendTooltipMouseLeave() {
  clearFrontendTimeouts()
  isFrontendTooltipOpen.value = false
}

function onBackendMouseEnter() {
  clearBackendTimeouts()
  backendOpenTimeout = setTimeout(() => {
    isBackendTooltipOpen.value = true
  }, 200)
}

function onBackendMouseLeave() {
  clearBackendTimeouts()
  backendCloseTimeout = setTimeout(() => {
    isBackendTooltipOpen.value = false
  }, 100)
}

function onBackendTooltipMouseEnter() {
  clearBackendTimeouts()
}

function onBackendTooltipMouseLeave() {
  clearBackendTimeouts()
  isBackendTooltipOpen.value = false
}

onBeforeUnmount(() => {
  clearFrontendTimeouts()
  clearBackendTimeouts()
})

// Agent-managed in-place UI update ('ui-update' feature): the agent
// checks the fork's published bundle and swaps it in while running.
const { hasAgent, hasFeature, ready: controlReady } = useControlInfo()
const agentUIStatus = ref<UIUpdateStatus | undefined>(undefined)
const agentUIUpdateAvailable = computed(() =>
  agentUIStatus.value ? agentUIStatus.value.updateAvailable : undefined,
)
const agentUIVersionsLabel = computed(() =>
  agentUIStatus.value
    ? uiUpdateVersionsLabel(agentUIStatus.value.current, agentUIStatus.value.latest)
    : '',
)

async function fetchAgentUIUpdate() {
  if (!hasFeature('ui-update')) return
  try {
    agentUIStatus.value = await useControlApi().checkUIUpdate()
  } catch (err) {
    console.error('Failed to check agent UI update:', err)
  }
}

// Fetch release info
async function fetchReleaseInfo() {
  if (!actualFrontendVersion.value || !actualBackendVersion.value) return

  if (hasAgent.value) {
    await fetchAgentUIUpdate()
  } else {
    try {
      frontendRelease.value = await frontendReleaseAPI(
        actualFrontendVersion.value,
      )
    } catch (err) {
      console.error('Failed to fetch frontend release:', err)
    }
  }

  try {
    backendRelease.value = await backendReleaseAPI(actualBackendVersion.value)
  } catch (err) {
    console.error('Failed to fetch backend release:', err)
  }
}

// Fetch releases list
async function fetchReleases() {
  isLoadingFrontendReleases.value = true
  isLoadingBackendReleases.value = true

  if (hasAgent.value) {
    // Agent mode: tooltip shows fork bundle update info, never the
    // upstream changelog (it is not installable from here).
    isLoadingFrontendReleases.value = false
  } else {
    try {
      frontendReleases.value = await fetchFrontendReleasesAPI(
        actualFrontendVersion.value,
        10,
      )
    } catch (err) {
      console.error('Failed to fetch frontend releases:', err)
    } finally {
      isLoadingFrontendReleases.value = false
    }
  }

  try {
    backendReleases.value = await fetchBackendReleasesAPI(
      actualBackendVersion.value,
      10,
    )
  } catch (err) {
    console.error('Failed to fetch backend releases:', err)
  } finally {
    isLoadingBackendReleases.value = false
  }
}

// Agent-managed installs (mxserver): the kernel badge stays
// display-only (kernel updates via the Control page; the kernel's
// /upgrade cannot work there). The frontend badge is driven by the
// agent's 'ui-update' check when advertised, else display-only.
const frontendUpdateAvailable = computed(() =>
  effectiveFrontendUpdateAvailable(
    frontendRelease.value?.isUpdateAvailable,
    hasAgent.value,
    agentUIUpdateAvailable.value,
  ),
)
const backendUpdateAvailable = computed(() =>
  effectiveUpdateAvailable(backendRelease.value?.isUpdateAvailable, hasAgent.value),
)
// Visible signs at every stage: ping when a newer bundle waits,
// spinner + disabled while downloading/swapping.
const frontendBadge = computed(() =>
  uiUpdateBadgeState(frontendUpdateAvailable.value, upgradingUI.value),
)

// Upgrade handlers
async function handleFrontendUpgrade() {
  if (upgradingUI.value || !frontendUpdateAvailable.value) return

  // #2069: the version badge reads as a passive display, but a click upgrades
  // the dashboard (downloads/replaces the UI). Guard the accidental click with a
  // confirm — same pattern as Sidebar's restartCoreConfirm.
  const agentUpdate = hasFeature('ui-update')
  const confirmText = agentUpdate
    ? t('uiUpdateConfirm', { versions: agentUIVersionsLabel.value })
    : t('upgradeUIConfirm')
  if (!window.confirm(confirmText)) return

  if (agentUpdate) {
    agentUpgradingUI.value = true
    try {
      await useControlApi().updateUI()
      // Same cache activation upstream does after the kernel's
      // upgrade/ui (useApi.upgradeUIAPI): without it the reload can
      // be served the old dashboard from the service worker cache.
      await updateDashboardServiceWorker()
      window.location.reload()
    } catch (err) {
      console.error('Agent UI update failed:', err)
      toast.error(t('uiUpdateFailed'), {
        description: controlErrorMessage(err),
      })
      agentUpgradingUI.value = false
    }
    return
  }

  if (await configActions.upgradeUIAPI()) {
    window.location.reload()
  }
}

async function handleBackendUpgrade() {
  if (upgradingBackend.value || !backendUpdateAvailable.value) return

  // #2069: same accidental-click guard as the dashboard upgrade above.
  if (!window.confirm(t('upgradeCoreConfirm'))) return

  if (await configActions.upgradeBackendAPI()) {
    window.location.reload()
  }
}

// Collapsed sidebar rail: the default-collapsed sidebar previously rendered
// nothing here, hiding both the versions and the update-available ping. Surface
// them on one compact button (title/aria for the versions, ping for an update).
const { t } = useI18n()

const hasUpdate = computed(
  () => frontendUpdateAvailable.value || backendUpdateAvailable.value,
)

const versionsTitle = computed(() => {
  const base = `${t('panelVersionLabel')} ${actualFrontendVersion.value} · ${t('kernelVersionLabel')} ${actualBackendVersion.value}`
  if (upgradingUI.value) return `${base} — ${t('uiUpdating')}`
  if (agentUIUpdateAvailable.value) {
    return `${base} — ${t('uiUpdateAvailable', { versions: agentUIVersionsLabel.value })}`
  }
  return hasUpdate.value ? `${base} — ${t('pwaUpdateAvailable')}` : base
})

function onCollapsedClick() {
  if (frontendUpdateAvailable.value) return handleFrontendUpgrade()
  if (backendUpdateAvailable.value) handleBackendUpgrade()
}

watch(controlReady, (ready) => {
  if (ready && hasAgent.value) fetchAgentUIUpdate()
})

// Watch for backend version changes
watch(
  actualBackendVersion,
  (newVersion) => {
    if (newVersion) {
      fetchReleaseInfo()
      fetchReleases()
    }
  },
  { immediate: true },
)
</script>

<template>
  <div
    v-if="!collapsed"
    class="grid w-fit max-w-full grid-cols-1 gap-2 pt-1"
    :class="horizontal ? 'grid-cols-2 sm:ml-auto sm:grid-cols-1' : 'mx-auto'"
  >
    <!-- Frontend Version -->
    <button
      ref="frontendReference"
      type="button"
      class="btn relative min-w-0 btn-sm"
      :disabled="frontendBadge.disabled"
      :title="versionsTitle"
      @click="handleFrontendUpgrade"
      @mouseenter="onFrontendMouseEnter"
      @mouseleave="onFrontendMouseLeave"
    >
      <!-- Update indicator -->
      <span
        v-if="frontendBadge.showPing"
        class="absolute top-2 right-2 inline-grid translate-x-1/2 -translate-y-1/2"
      >
        <span
          class="col-start-1 row-start-1 h-2 w-2 animate-ping rounded-full bg-info"
        />
        <span class="col-start-1 row-start-1 h-2 w-2 rounded-full bg-info" />
      </span>

      <span
        class="flex w-full min-w-0 items-center justify-start gap-1.5 text-left text-xs"
      >
        <span
          class="w-14 shrink-0 font-normal whitespace-nowrap text-base-content/60"
        >
          {{ t('panelVersionLabel') }}
        </span>
        <span class="truncate">{{ actualFrontendVersion }}</span>
        <span
          v-if="frontendBadge.showSpinner"
          class="inline-block h-4 w-4 shrink-0 animate-spin rounded-full border-2 border-current border-r-transparent"
        />
        <span v-if="upgradingUI" class="shrink-0 whitespace-nowrap">
          {{ t('uiUpdating') }}
        </span>
        <span
          v-else-if="agentUIUpdateAvailable"
          class="shrink-0 whitespace-nowrap text-info"
        >
          → v{{ agentUIStatus?.latest }}
        </span>
      </span>
    </button>

    <!-- Frontend Changelog Tooltip -->
    <Teleport to="body">
      <Transition
        enter-active-class="transition-opacity duration-150"
        leave-active-class="transition-opacity duration-100"
        enter-from-class="opacity-0"
        leave-to-class="opacity-0"
      >
        <div
          v-if="isFrontendTooltipOpen"
          ref="frontendFloating"
          :style="frontendFloatingStyles"
          class="z-70 max-h-96 overflow-y-auto rounded-xl bg-base-100 p-4 text-neutral-content shadow-xl"
          @mouseenter="onFrontendTooltipMouseEnter"
          @mouseleave="onFrontendTooltipMouseLeave"
        >
          <!-- Arrow -->
          <div
            ref="frontendArrow"
            class="absolute h-2 w-2 rotate-45 bg-base-100"
            :style="frontendArrowStyles"
          />
          <div v-if="hasAgent" class="max-w-xs text-sm">
            <div class="font-semibold">
              {{ t('panelVersionLabel') }} {{ actualFrontendVersion }}
            </div>
            <template v-if="agentUIStatus">
              <div v-if="agentUIUpdateAvailable" class="mt-1">
                {{
                  t('uiUpdateAvailable', { versions: agentUIVersionsLabel })
                }}
                <div class="mt-1 text-base-content/70">
                  {{ t('uiUpdateClickToUpdate') }}
                </div>
              </div>
              <div v-else class="mt-1 text-base-content/70">
                {{ t('uiUpToDate') }}
              </div>
            </template>
          </div>
          <Changelog
            v-else
            :releases="frontendReleases"
            :is-loading="isLoadingFrontendReleases"
          />
        </div>
      </Transition>
    </Teleport>

    <!-- Backend Version -->
    <button
      ref="backendReference"
      type="button"
      class="btn relative min-w-0 btn-sm"
      @click="handleBackendUpgrade"
      @mouseenter="onBackendMouseEnter"
      @mouseleave="onBackendMouseLeave"
    >
      <!-- Update indicator -->
      <span
        v-if="backendUpdateAvailable"
        class="absolute top-2 right-2 inline-grid translate-x-1/2 -translate-y-1/2"
      >
        <span
          class="col-start-1 row-start-1 h-2 w-2 animate-ping rounded-full bg-info"
        />
        <span class="col-start-1 row-start-1 h-2 w-2 rounded-full bg-info" />
      </span>

      <span
        class="flex w-full min-w-0 items-center justify-start gap-1.5 text-left text-xs"
      >
        <span
          class="w-14 shrink-0 font-normal whitespace-nowrap text-base-content/60"
        >
          {{ t('kernelVersionLabel') }}
        </span>
        <span class="truncate">{{ actualBackendVersion }}</span>
        <span
          v-if="upgradingBackend"
          class="inline-block h-4 w-4 shrink-0 animate-spin rounded-full border-2 border-current border-r-transparent"
        />
      </span>
    </button>

    <!-- Backend Changelog Tooltip -->
    <Teleport to="body">
      <Transition
        enter-active-class="transition-opacity duration-150"
        leave-active-class="transition-opacity duration-100"
        enter-from-class="opacity-0"
        leave-to-class="opacity-0"
      >
        <div
          v-if="isBackendTooltipOpen"
          ref="backendFloating"
          :style="backendFloatingStyles"
          class="z-70 max-h-96 overflow-y-auto rounded-xl bg-base-100 p-4 text-neutral-content shadow-xl"
          @mouseenter="onBackendTooltipMouseEnter"
          @mouseleave="onBackendTooltipMouseLeave"
        >
          <!-- Arrow -->
          <div
            ref="backendArrow"
            class="absolute h-2 w-2 rotate-45 bg-base-100"
            :style="backendArrowStyles"
          />
          <Changelog
            :releases="backendReleases"
            :is-loading="isLoadingBackendReleases"
          />
        </div>
      </Transition>
    </Teleport>
  </div>

  <!-- Collapsed sidebar rail: one compact button keeps the versions reachable
       (title/aria-label) and the update ping visible, instead of rendering
       nothing in the default-collapsed sidebar. -->
  <div v-else class="flex justify-center pt-1">
    <button
      type="button"
      class="press-tactile relative flex aspect-square w-9 items-center justify-center rounded-lg border border-[color-mix(in_oklab,var(--color-base-content)_10%,transparent)] bg-transparent text-base-content/70 hover:border-[color-mix(in_oklab,var(--color-base-content)_20%,transparent)] hover:bg-[color-mix(in_oklab,var(--color-base-content)_5%,transparent)] hover:text-base-content"
      :title="versionsTitle"
      :aria-label="versionsTitle"
      :disabled="upgradingUI"
      @click="onCollapsedClick"
    >
      <IconInfoCircle class="h-5 w-5" />
      <span
        v-if="hasUpdate"
        aria-hidden="true"
        class="absolute -top-0.5 -right-0.5 inline-grid"
      >
        <span
          class="col-start-1 row-start-1 h-2 w-2 animate-ping rounded-full bg-info"
        />
        <span class="col-start-1 row-start-1 h-2 w-2 rounded-full bg-info" />
      </span>
    </button>
  </div>
</template>
