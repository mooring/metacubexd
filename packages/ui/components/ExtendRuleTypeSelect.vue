<script setup lang="ts">
import { autoUpdate, flip, offset, shift, useFloating } from '@floating-ui/vue'
import { IconCheck, IconChevronDown } from '@tabler/icons-vue'
import { useMenuKeyboard } from '~/composables/useMenuKeyboard'
import {
  EXTEND_RULE_DESCRIPTIONS,
  EXTEND_RULE_TYPES,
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
</script>

<template>
  <div class="relative">
    <button
      ref="reference"
      type="button"
      class="flex h-8 w-full cursor-pointer items-center justify-between gap-2 rounded-lg border border-base-content/20 bg-base-100 px-2.5 text-sm transition-colors hover:border-primary/40"
      :class="{ 'border-primary/40': isOpen }"
      aria-haspopup="menu"
      :aria-expanded="isOpen"
      :aria-label="label"
      @click.stop="isOpen = !isOpen"
    >
      <span class="flex min-w-0 items-baseline gap-1.5">
        <strong class="shrink-0 font-semibold">{{ modelValue }}</strong>
        <span v-if="description" class="truncate text-primary">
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
          class="z-70 max-h-80 w-[26rem] max-w-[92vw] overflow-y-auto rounded-xl border border-base-content/10 bg-base-300/98 p-1.5 shadow-[0_10px_40px_rgb(0_0_0/0.3)] backdrop-blur-[12px]"
          @keydown="onKeydown"
        >
          <button
            v-for="t in typeOptions"
            :key="t"
            type="button"
            role="menuitem"
            :aria-current="t === modelValue"
            class="flex w-full cursor-pointer items-center justify-between gap-3 rounded-lg px-2.5 py-1.5 text-sm text-base-content transition-colors hover:bg-base-content/8"
            :class="{ 'bg-primary/15 text-primary': t === modelValue }"
            @click="select(t)"
          >
            <span class="flex min-w-0 items-baseline gap-1.5">
              <strong class="shrink-0 font-semibold">{{ t }}</strong>
              <span
                class="truncate text-primary"
                :title="EXTEND_RULE_DESCRIPTIONS[t]"
              >
                - {{ EXTEND_RULE_DESCRIPTIONS[t] }}
              </span>
            </span>
            <IconCheck v-if="t === modelValue" :size="16" class="shrink-0" />
          </button>
        </div>
      </Transition>
    </Teleport>
  </div>
</template>
