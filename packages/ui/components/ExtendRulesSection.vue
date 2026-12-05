<!-- packages/ui/components/ExtendRulesSection.vue -->
<script setup lang="ts">
import type { ExtendRuleParts, ExtendRuleRow } from '~/utils/extendRule'

import {
  IconArrowDown,
  IconArrowUp,
  IconCheck,
  IconPencil,
  IconPlus,
  IconTrash,
  IconX,
} from '@tabler/icons-vue'
import {
  EXTEND_RULE_TYPES,
  isExtendRuleComplete,
  nextExtendRuleId,
} from '~/utils/extendRule'

// One extend list (prepend / append / delete) as a Clash
// Verge-style structured editor: an add form (type, content,
// policy, options) plus one row per rule with edit, delete and
// up/down reorder — rule order is match order, so reordering is a
// first-class action. Raw rows (logical rules, unparseable lines)
// display verbatim and can be moved/deleted but not restructured.
const props = defineProps<{
  title: string
  modelValue: ExtendRuleRow[]
  policies: string[]
  datalistId: string
}>()
const emit = defineEmits<{
  'update:modelValue': [rows: ExtendRuleRow[]]
}>()

const { t } = useI18n()

const draft = ref<ExtendRuleParts>({
  type: 'DOMAIN-SUFFIX',
  content: '',
  policy: '',
  extra: '',
})
const draftComplete = computed(() =>
  isExtendRuleComplete({ ...draft.value, raw: null }),
)

const editingId = ref<number | null>(null)
const editBuf = ref<ExtendRuleParts>({
  type: '',
  content: '',
  policy: '',
  extra: '',
})
const editComplete = computed(() =>
  isExtendRuleComplete({ ...editBuf.value, raw: null }),
)

// The type dropdown offers the known rule types plus the edited
// row's own type when it is a less common one, so editing never
// silently rewrites it.
const editTypeOptions = computed(() => {
  const cur = editBuf.value.type
  return cur && !EXTEND_RULE_TYPES.includes(cur)
    ? [cur, ...EXTEND_RULE_TYPES]
    : EXTEND_RULE_TYPES
})

function commit(rows: ExtendRuleRow[]) {
  emit('update:modelValue', rows)
}

function addRule() {
  if (!draftComplete.value) return
  commit([
    ...props.modelValue,
    { id: nextExtendRuleId(), ...draft.value, raw: null },
  ])
  draft.value = { type: draft.value.type, content: '', policy: '', extra: '' }
}

function removeRule(id: number) {
  if (editingId.value === id) editingId.value = null
  commit(props.modelValue.filter((r) => r.id !== id))
}

function moveRule(idx: number, delta: number) {
  const next = [...props.modelValue]
  const target = idx + delta
  if (target < 0 || target >= next.length) return
  const removed = next.splice(idx, 1)
  if (!removed.length) return
  next.splice(target, 0, ...removed)
  commit(next)
}

function startEdit(row: ExtendRuleRow) {
  editingId.value = row.id
  editBuf.value = {
    type: row.type,
    content: row.content,
    policy: row.policy,
    extra: row.extra,
  }
}

function confirmEdit(id: number) {
  if (!editComplete.value) return
  commit(
    props.modelValue.map((r) => (r.id === id ? { ...r, ...editBuf.value } : r)),
  )
  editingId.value = null
}
</script>

<template>
  <div class="flex flex-col gap-2">
    <label class="text-sm font-medium">{{ title }}</label>

    <!-- Add form -->
    <div class="flex flex-wrap items-center gap-2">
      <select
        v-model="draft.type"
        class="select select-sm select-bordered font-mono text-xs"
        :aria-label="t('type')"
      >
        <option v-for="type in EXTEND_RULE_TYPES" :key="type" :value="type">
          {{ type }}
        </option>
      </select>
      <input
        v-model="draft.content"
        class="input input-sm input-bordered min-w-40 flex-1 font-mono text-xs"
        :disabled="draft.type === 'MATCH'"
        :placeholder="t('extendRuleContent')"
        :aria-label="t('extendRuleContent')"
        spellcheck="false"
        @keyup.enter="addRule"
      />
      <input
        v-model="draft.policy"
        class="input input-sm input-bordered w-44 font-mono text-xs"
        :list="datalistId"
        :placeholder="t('policy')"
        :aria-label="t('policy')"
        spellcheck="false"
        @keyup.enter="addRule"
      />
      <input
        v-model="draft.extra"
        class="input input-sm input-bordered w-32 font-mono text-xs"
        placeholder="no-resolve"
        :aria-label="t('extendRuleOptions')"
        spellcheck="false"
        @keyup.enter="addRule"
      />
      <button
        class="btn btn-sm btn-primary"
        :disabled="!draftComplete"
        @click="addRule"
      >
        <IconPlus :size="14" />
        {{ t('extendAddRule') }}
      </button>
      <datalist :id="datalistId">
        <option v-for="p in policies" :key="p" :value="p" />
      </datalist>
    </div>

    <!-- Rule rows -->
    <p v-if="!modelValue.length" class="text-xs opacity-50">
      {{ t('extendNoRules') }}
    </p>
    <div
      v-else
      class="flex flex-col divide-y divide-base-content/10 rounded-box border border-base-content/10"
    >
      <div
        v-for="(row, idx) in modelValue"
        :key="row.id"
        class="flex items-center gap-2 px-2 py-1.5"
      >
        <!-- Edit mode -->
        <template v-if="editingId === row.id">
          <select
            v-model="editBuf.type"
            class="select select-sm select-bordered font-mono text-xs"
            :aria-label="t('type')"
          >
            <option v-for="type in editTypeOptions" :key="type" :value="type">
              {{ type }}
            </option>
          </select>
          <input
            v-model="editBuf.content"
            class="input input-sm input-bordered min-w-40 flex-1 font-mono text-xs"
            :disabled="editBuf.type === 'MATCH'"
            :placeholder="t('extendRuleContent')"
            :aria-label="t('extendRuleContent')"
            spellcheck="false"
            @keyup.enter="confirmEdit(row.id)"
          />
          <input
            v-model="editBuf.policy"
            class="input input-sm input-bordered w-44 font-mono text-xs"
            :list="datalistId"
            :placeholder="t('policy')"
            :aria-label="t('policy')"
            spellcheck="false"
            @keyup.enter="confirmEdit(row.id)"
          />
          <input
            v-model="editBuf.extra"
            class="input input-sm input-bordered w-32 font-mono text-xs"
            placeholder="no-resolve"
            :aria-label="t('extendRuleOptions')"
            spellcheck="false"
            @keyup.enter="confirmEdit(row.id)"
          />
          <button
            class="btn btn-xs btn-ghost"
            :disabled="!editComplete"
            :title="t('save')"
            @click="confirmEdit(row.id)"
          >
            <IconCheck :size="14" />
          </button>
          <button
            class="btn btn-xs btn-ghost"
            :title="t('cancel')"
            @click="editingId = null"
          >
            <IconX :size="14" />
          </button>
        </template>

        <!-- Display mode -->
        <template v-else>
          <template v-if="row.raw != null">
            <span class="flex-1 truncate font-mono text-xs">{{ row.raw }}</span>
          </template>
          <template v-else>
            <span class="badge badge-sm font-mono">{{ row.type }}</span>
            <span class="flex-1 truncate font-mono text-xs">
              {{ row.type === 'MATCH' ? '—' : row.content }}
            </span>
            <span class="font-mono text-xs">{{ row.policy }}</span>
            <span
              v-if="row.extra"
              class="badge badge-ghost badge-sm font-mono"
            >
              {{ row.extra }}
            </span>
          </template>
          <button
            class="btn btn-xs btn-ghost"
            :disabled="idx === 0"
            :title="t('moveUp')"
            @click="moveRule(idx, -1)"
          >
            <IconArrowUp :size="14" />
          </button>
          <button
            class="btn btn-xs btn-ghost"
            :disabled="idx === modelValue.length - 1"
            :title="t('moveDown')"
            @click="moveRule(idx, 1)"
          >
            <IconArrowDown :size="14" />
          </button>
          <button
            v-if="row.raw == null"
            class="btn btn-xs btn-ghost"
            :title="t('edit')"
            @click="startEdit(row)"
          >
            <IconPencil :size="14" />
          </button>
          <button
            class="btn btn-xs btn-ghost text-error"
            :title="t('delete')"
            @click="removeRule(row.id)"
          >
            <IconTrash :size="14" />
          </button>
        </template>
      </div>
    </div>
  </div>
</template>
