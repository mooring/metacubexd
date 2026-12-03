<script setup lang="ts">
import {
  PROXIES_CARD_SIZE_GAP,
  PROXIES_CARD_SIZE_MIN_WIDTH,
  PROXIES_DISPLAY_MODE,
  PROXIES_ORDERING_TYPE,
} from '~/constants'

interface Props {
  isOpen?: boolean
}

withDefaults(defineProps<Props>(), {
  isOpen: false,
})

const emit = defineEmits<{
  collapse: [value: boolean]
}>()

const configStore = useConfigStore()
const { t } = useI18n()

const displayMode = computed(() => configStore.proxiesDisplayMode)

const isCardMode = computed(
  () => displayMode.value === PROXIES_DISPLAY_MODE.CARD,
)

const isTableMode = computed(
  () => displayMode.value === PROXIES_DISPLAY_MODE.TABLE,
)

// body 容器布局:card=grid,其余按 flex 变体
const bodyLayoutClass = computed(() => {
  switch (displayMode.value) {
    case PROXIES_DISPLAY_MODE.CARD:
      return 'grid'
    case PROXIES_DISPLAY_MODE.TABLE:
      return 'flex flex-col gap-1'
    default:
      // List 用纵向 flex
      return 'flex flex-col gap-3'
  }
})

const cardGridStyle = computed(() => ({
  // min(100%, Npx) keeps auto-fill from overflowing narrow two-column panels
  gridTemplateColumns: `repeat(auto-fill, minmax(min(100%, ${PROXIES_CARD_SIZE_MIN_WIDTH[configStore.proxiesCardSize]}px), 1fr))`,
  gap: `${PROXIES_CARD_SIZE_GAP[configStore.proxiesCardSize]}px`,
}))

// Table-mode column headers double as sort controls for the shared
// proxies ordering (the same state the sort dropdown drives). Clicking
// a column selects it; clicking the active column flips direction.
// Capability columns start with supported-first (DESC) — that's the
// order you want when scanning for a UDP/XUDP-capable node.
const sortArrow = (
  asc: PROXIES_ORDERING_TYPE,
  desc: PROXIES_ORDERING_TYPE,
) =>
  configStore.proxiesOrderingType === asc
    ? ' ↑'
    : configStore.proxiesOrderingType === desc
      ? ' ↓'
      : ''

const cycleSort = (
  asc: PROXIES_ORDERING_TYPE,
  desc: PROXIES_ORDERING_TYPE,
  firstClick: PROXIES_ORDERING_TYPE = asc,
) => {
  const cur = configStore.proxiesOrderingType
  configStore.proxiesOrderingType = cur === asc ? desc : cur === desc ? asc : firstClick
}

const nameHeader = computed(
  () =>
    t('name', 'Name') +
    sortArrow(PROXIES_ORDERING_TYPE.NAME_ASC, PROXIES_ORDERING_TYPE.NAME_DESC),
)
const typeHeader = computed(
  () =>
    t('type', 'Type') +
    sortArrow(PROXIES_ORDERING_TYPE.TYPE_ASC, PROXIES_ORDERING_TYPE.TYPE_DESC),
)
const udpHeader = computed(
  () =>
    t('udp', 'UDP') +
    sortArrow(PROXIES_ORDERING_TYPE.UDP_ASC, PROXIES_ORDERING_TYPE.UDP_DESC),
)
const xudpHeader = computed(
  () =>
    'XUDP' +
    sortArrow(
      PROXIES_ORDERING_TYPE.XUDP_ASC,
      PROXIES_ORDERING_TYPE.XUDP_DESC,
    ),
)
const latencyHeader = computed(
  () =>
    t('latency', 'Latency') +
    sortArrow(
      PROXIES_ORDERING_TYPE.LATENCY_ASC,
      PROXIES_ORDERING_TYPE.LATENCY_DESC,
    ),
)
</script>

<template>
  <div
    class="min-w-0 overflow-x-clip rounded-xl transition-[background,border-color] duration-200 ease-out select-none hover:border-[color-mix(in_oklab,var(--color-primary)_40%,transparent)] hover:bg-[color-mix(in_oklab,var(--color-base-200)_95%,transparent)]"
    style="
      background: color-mix(in oklab, var(--color-base-200) 80%, transparent);
      border: 1px solid
        color-mix(in oklab, var(--color-base-content) 10%, transparent);
      box-shadow: var(--lift-1);
    "
  >
    <div
      class="flex min-w-0 cursor-pointer items-center justify-between p-4 pr-3 text-xl font-medium text-[var(--color-base-content)]"
      @click="emit('collapse', !isOpen)"
    >
      <slot name="title" />
      <div
        class="flex h-6 w-6 shrink-0 items-center justify-center text-[color-mix(in_oklab,var(--color-base-content)_50%,transparent)] transition-transform duration-[var(--dur-slow)] ease-[var(--ease-soft)]"
        :class="isOpen ? 'rotate-180' : ''"
      >
        <svg
          class="h-4 w-4"
          xmlns="http://www.w3.org/2000/svg"
          viewBox="0 0 24 24"
          fill="none"
          stroke="currentColor"
          stroke-width="2"
          stroke-linecap="round"
          stroke-linejoin="round"
        >
          <path d="m6 9 6 6 6-6" />
        </svg>
      </div>
    </div>

    <div
      class="px-4 pt-2 pb-4 transition-opacity duration-300 ease-out"
      :class="[isOpen ? 'opacity-100' : 'hidden opacity-0', bodyLayoutClass]"
      :style="isCardMode ? cardGridStyle : undefined"
    >
      <template v-if="isOpen">
        <div
          v-if="isTableMode"
          class="flex min-w-0 items-center gap-2 px-3 pb-1 text-[0.7rem] font-semibold tracking-wide text-base-content/40 uppercase"
        >
          <span class="w-4 shrink-0" />
          <button
            type="button"
            class="min-w-0 flex-1 cursor-pointer text-left hover:text-base-content/80"
            :title="t('sortBy')"
            @click="
              cycleSort(
                PROXIES_ORDERING_TYPE.NAME_ASC,
                PROXIES_ORDERING_TYPE.NAME_DESC,
              )
            "
          >
            {{ nameHeader }}
          </button>
          <button
            type="button"
            class="hidden w-16 shrink-0 cursor-pointer text-right hover:text-base-content/80 sm:block"
            :title="t('sortBy')"
            @click="
              cycleSort(
                PROXIES_ORDERING_TYPE.TYPE_ASC,
                PROXIES_ORDERING_TYPE.TYPE_DESC,
              )
            "
          >
            {{ typeHeader }}
          </button>
          <button
            type="button"
            class="w-9 shrink-0 cursor-pointer text-center hover:text-base-content/80"
            :title="t('sortBy')"
            @click="
              cycleSort(
                PROXIES_ORDERING_TYPE.UDP_ASC,
                PROXIES_ORDERING_TYPE.UDP_DESC,
                PROXIES_ORDERING_TYPE.UDP_DESC,
              )
            "
          >
            {{ udpHeader }}
          </button>
          <button
            type="button"
            class="w-11 shrink-0 cursor-pointer text-center hover:text-base-content/80"
            :title="t('sortBy')"
            @click="
              cycleSort(
                PROXIES_ORDERING_TYPE.XUDP_ASC,
                PROXIES_ORDERING_TYPE.XUDP_DESC,
                PROXIES_ORDERING_TYPE.XUDP_DESC,
              )
            "
          >
            {{ xudpHeader }}
          </button>
          <button
            type="button"
            class="w-14 shrink-0 cursor-pointer text-right hover:text-base-content/80"
            :title="t('sortBy')"
            @click="
              cycleSort(
                PROXIES_ORDERING_TYPE.LATENCY_ASC,
                PROXIES_ORDERING_TYPE.LATENCY_DESC,
              )
            "
          >
            {{ latencyHeader }}
          </button>
        </div>
        <slot />
      </template>
    </div>
  </div>
</template>
