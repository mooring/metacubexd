<script setup lang="ts">
import { autoUpdate, flip, offset, shift, useFloating } from '@floating-ui/vue'
import { IconCheck, IconChevronDown, IconSearch } from '@tabler/icons-vue'
import { useMenuKeyboard } from '~/composables/useMenuKeyboard'
import {
  EXTEND_RULE_DESCRIPTIONS,
  EXTEND_RULE_TYPES,
  filterExtendRuleTypes,
} from '~/utils/extendRule'

// Type picker for the Extend rule form: a native <select> cannot
// style its options, so this mirrors IconMenuSelect's floating
// menu wiring to render each option as the user asked — the type
// name bold, then its one-line definition in the highlight
// (primary) color: IP-CIDR - Match IP address range. The closed
// button shows the selected item the same way.
const props = defineProps<{
  modelValue: string
  // Defaults to the full mihomo type list; the edit form passes a
  // list that also carries the row's current type when it is not
  // a standard one, so it stays selectable.
  options?: string[]
  label?: string
}>()

const emit = defineEmits<{ 'update:modelValue': [value: string] }>()

const reference = ref<HTMLElement | null>(null)
const floating = ref<HTMLElement | null>(null)
const isOpen = ref(false)

const { floatingStyles } = useFloating(reference, floating, {
  placement: 'bottom-start',
  middleware: [offset(4), flip(), shift({ padding: 8 })],
  whileElementsMounted: autoUpdate,
})

const { onKeydown } = useMenuKeyboard({
  isOpen,
  triggerEl: reference,
  menuEl: floating,
  close: () => {
    isOpen.value = false
  },
})

function select(value: string) {
  emit('update:modelValue', value)
  isOpen.value = false
}

function onClickOutside(event: MouseEvent) {
  const target = event.target as Node
  if (!reference.value?.contains(target) && !floating.value?.contains(target)) {
    isOpen.value = false
  }
}

onMounted(() => document.addEventListener('click', onClickOutside))
onUnmounted(() => document.removeEventListener('click', onClickOutside))

const typeOptions = computed(() => props.options ?? EXTEND_RULE_TYPES)

const description = computed(
  () => EXTEND_RULE_DESCRIPTIONS[props.modelValue] ?? '',
)

const { t } = useI18n()

// Keyword filtering: the menu opens with the search input
// focused, so typing filters the 37 types immediately (name and
// definition). This watcher is registered after useMenuKeyboard's
// own open watcher, so the input wins focus over the selected
// item; closing resets the keyword.
const query = ref('')
const searchInput = ref<HTMLInputElement | null>(null)
const visibleOptions = computed(() =>
  filterExtendRuleTypes(query.value, typeOptions.value),
)

watch(isOpen, (open) => {
  if (open) {
    void nextTick(() => searchInput.value?.focus())
  } else {
    query.value = ''
  }
})

function onSearchKeydown(e: KeyboardEvent) {
  if (e.key === 'Enter') {
    e.preventDefault()
    const first = visibleOptions.value[0]
    if (first) select(first)
  } else if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
    // The menu handler's index math assumes focus is on an item;
    // from the input, Down means the first item and Up the last.
    e.preventDefault()
    e.stopPropagation()
    const items =
      floating.value?.querySelectorAll<HTMLElement>('[role="menuitem"]')
    if (!items?.length) return
    const el = e.key === 'ArrowDown' ? items[0] : items[items.length - 1]
    el?.focus()
  }
}
</script>

<template>
  <div class="relative">
    <button
      ref="reference"
      type="button"
      class="flex h-8 w-full cursor-pointer items-center justify-between gap-2 rounded-lg border border-base-content/20 bg-base-100 px-2.5 text-left text-sm transition-colors hover:border-primary/40"
      :class="{ 'border-primary/40': isOpen }"
      aria-haspopup="menu"
      :aria-expanded="isOpen"
      :aria-label="label"
      @click.stop="isOpen = !isOpen"
    >
      <span class="flex min-w-0 items-baseline gap-1.5">
        <strong class="shrink-0 font-mono font-semibold">
          {{ modelValue }}
        </strong>
        <span
          v-if="description"
          class="truncate text-primary"
          :title="description"
        >
          - {{ description }}
        </span>
      </span>
      <IconChevronDown :size="14" class="shrink-0 opacity-60" />
    </button>

    <Teleport to="body">
      <Transition
        enter-active-class="transition-opacity duration-150"
        leave-active-class="transition-opacity duration-100"
        enter-from-class="opacity-0"
        leave-to-class="opacity-0"
      >
        <div
          v-if="isOpen"
          ref="floating"
          :style="floatingStyles"
          role="menu"
          class="z-70 flex max-h-80 w-[42rem] max-w-[94vw] flex-col rounded-xl border border-base-content/10 bg-base-300/98 shadow-[0_10px_40px_rgb(0_0_0/0.3)] backdrop-blur-[12px]"
          @keydown="onKeydown"
        >
          <div class="p-1.5 pb-0">
            <label
              class="flex h-8 w-full items-center gap-2 rounded-lg border border-base-content/15 bg-base-100 px-2.5"
            >
              <IconSearch :size="14" class="shrink-0 opacity-50" />
              <input
                ref="searchInput"
                v-model="query"
                type="text"
                class="min-w-0 flex-1 bg-transparent text-sm outline-none"
                :placeholder="t('search')"
                @keydown="onSearchKeydown"
              />
            </label>
          </div>
          <div class="overflow-x-hidden overflow-y-auto p-1.5">
            <button
              v-for="t in visibleOptions"
              :key="t"
              type="button"
              role="menuitem"
              :aria-current="t === modelValue"
              class="flex w-full cursor-pointer items-center justify-between gap-3 rounded-lg px-2.5 py-1.5 text-left text-sm text-base-content transition-colors hover:bg-base-content/8"
              :class="{ 'bg-primary/15 text-primary': t === modelValue }"
              @click="select(t)"
            >
              <span class="flex min-w-0 flex-1 items-baseline gap-1.5">
                <strong
                  class="min-w-[20em] shrink-0 truncate font-mono text-[13px] font-semibold"
                >
                  {{ t }}
                </strong>
                <span
                  class="min-w-0 flex-1 truncate text-primary"
                  :title="EXTEND_RULE_DESCRIPTIONS[t]"
                >
                  - {{ EXTEND_RULE_DESCRIPTIONS[t] }}
                </span>
              </span>
              <IconCheck
                v-if="t === modelValue"
                :size="16"
                class="shrink-0"
              />
            </button>
            <div
              v-if="!visibleOptions.length"
              class="px-2.5 py-2 text-sm opacity-50"
            >
              {{ t('noData') }}
            </div>
          </div>
        </div>
      </Transition>
    </Teleport>
  </div>
</template>
