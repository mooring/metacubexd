<!-- packages/ui/components/ExtendRulesSection.vue -->
<script setup lang="ts">
import type {
  ExtendRuleParts,
  ExtendRuleRow,
  ExtendRuleSortKey,
} from '~/utils/extendRule'

import {
  IconArrowDown,
  IconArrowUp,
  IconCheck,
  IconChevronsDown,
  IconChevronsUp,
  IconPencil,
  IconPlus,
  IconSearch,
  IconTrash,
  IconX,
} from '@tabler/icons-vue'
import {
  explainExtendRule,
  EXTEND_RULE_TYPES,
  filterExtendRules,
  isExtendRuleComplete,
  nextExtendRuleId,
  sortExtendRules,
} from '~/utils/extendRule'

// One extend list (prepend / append / delete) as a Clash
// Verge-style structured editor: an add form (type, content,
// policy, options) plus one row per rule with edit, delete and
// up/down reorder — rule order is match order, so reordering is a
// first-class action. Raw rows (lines the editor could not
// decompose) display verbatim and can be moved/deleted but not
// restructured.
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

// Search over the already-set rules of this section. Display-only:
// the underlying list (and its order) is untouched, and reordering
// is hidden while a search is active because the visible indices
// no longer map to the real ones.
const query = ref('')
const searching = computed(() => query.value.trim() !== '')
const visibleRows = computed(() =>
  filterExtendRules(props.modelValue, query.value),
)

// The filter applies on keyup: each keystroke updates the query,
// which re-filters the rows and — through the pagination below —
// re-pages the page switcher over the filtered set.
function onSearchKeyup(e: KeyboardEvent) {
  query.value = (e.target as HTMLInputElement).value
}

// Client-side pagination over the visible rows (it composes with
// the search filter: paging applies to the filtered set). Changing
// the query or the page size restarts at page 1; when rows are
// deleted the page clamps back into range.
const PAGE_SIZES = [10, 20, 30, 40, 50]
const page = ref(1)
// The page size is a persisted browser preference (config store,
// localStorage) shared by all three sections, so a page refresh
// restores the selected count. A stored value outside the offered
// sizes (e.g. hand-edited) falls back to 20.
const configStore = useConfigStore()
const pageSize = computed({
  get: () =>
    PAGE_SIZES.includes(configStore.extendRulesPageSize)
      ? configStore.extendRulesPageSize
      : 20,
  set: (v: number) => {
    configStore.extendRulesPageSize = v
  },
})
const jumpText = ref('')
const totalPages = computed(() =>
  Math.max(1, Math.ceil(visibleRows.value.length / pageSize.value)),
)
const pagedRows = computed(() =>
  visibleRows.value.slice(
    (page.value - 1) * pageSize.value,
    page.value * pageSize.value,
  ),
)
const showPagination = computed(
  () => visibleRows.value.length > (PAGE_SIZES[0] ?? 10),
)
// Numbered page buttons, windowed with '…' gaps past 7 pages.
const pageList = computed<(number | '…')[]>(() => {
  const total = totalPages.value
  const cur = page.value
  if (total <= 7) {
    return Array.from({ length: total }, (_, i) => i + 1)
  }
  const pages = [
    ...new Set(
      [1, 2, cur - 1, cur, cur + 1, total - 1, total].filter(
        (p) => p >= 1 && p <= total,
      ),
    ),
  ].sort((a, b) => a - b)
  const out: (number | '…')[] = []
  let prev = 0
  for (const p of pages) {
    if (prev && p - prev > 1) out.push('…')
    out.push(p)
    prev = p
  }
  return out
})

watch(query, () => {
  page.value = 1
})
watch(pageSize, () => {
  page.value = 1
})
watch(totalPages, (tp) => {
  if (page.value > tp) page.value = tp
})

function onJump() {
  const n = Number.parseInt(jumpText.value, 10)
  if (Number.isFinite(n)) {
    page.value = Math.min(Math.max(1, n), totalPages.value)
  }
  jumpText.value = ''
}

// A visible row's position in the full list — paging and filtering
// change the visible index, moves act on the real one.
const realIndex = (row: ExtendRuleRow) => props.modelValue.indexOf(row)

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

// Column sort: clicking a table column header reorders the
// WHOLE list by that field (type / content / policy / options,
// which sorts by the trailing parameters) — a real reorder,
// since rule order is match order, persisted on save. Clicking
// the active column again reverses the direction.
const sortKey = ref<ExtendRuleSortKey | null>(null)
const sortDir = ref<'asc' | 'desc'>('asc')
const sortColumns = computed<{ key: ExtendRuleSortKey; label: string }[]>(
  () => [
    { key: 'type', label: t('type') },
    { key: 'content', label: t('extendRuleContent') },
    { key: 'policy', label: t('policy') },
    { key: 'extra', label: t('extendRuleOptions') },
  ],
)

function onSort(key: ExtendRuleSortKey) {
  if (sortKey.value === key) {
    sortDir.value = sortDir.value === 'asc' ? 'desc' : 'asc'
  } else {
    sortKey.value = key
    sortDir.value = 'asc'
  }
  commit(sortExtendRules(props.modelValue, key, sortDir.value))
  page.value = 1
}

function addRule() {
  if (!draftComplete.value) return
  // New rules are inserted as the FIRST record, not appended:
  // rule order is match order, so a fresh rule usually wants
  // priority. The view resets to page 1 (and any active search is
  // cleared) so the new record is immediately visible.
  commit([
    { id: nextExtendRuleId(), ...draft.value, raw: null },
    ...props.modelValue,
  ])
  page.value = 1
  query.value = ''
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

function moveRuleToEdge(idx: number, edge: 'first' | 'last') {
  const next = [...props.modelValue]
  const removed = next.splice(idx, 1)
  if (!removed.length) return
  if (edge === 'first') next.unshift(...removed)
  else next.push(...removed)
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
  <div class="flex min-h-0 flex-1 flex-col gap-2">
    <div class="flex shrink-0 items-center">
      <label class="shrink-0 text-sm font-medium">{{ title }}</label>
      <label
        class="input input-sm input-bordered ml-[2em] flex min-w-0 flex-1 items-center gap-1.5"
      >
        <IconSearch :size="14" class="shrink-0 opacity-50" />
        <input
          :value="query"
          class="min-w-0 flex-1 text-xs"
          :placeholder="t('search')"
          :aria-label="t('search')"
          spellcheck="false"
          @keyup="onSearchKeyup"
        />
        <button
          v-if="searching"
          class="shrink-0 opacity-50 hover:opacity-100"
          :title="t('cancel')"
          @click="query = ''"
        >
          <IconX :size="14" />
        </button>
      </label>
      <!-- Search flexes to fill the gap; page actions (Save) at the right. -->
      <div class="shrink-0 pl-2">
        <slot name="actions" />
      </div>
    </div>

    <!-- Add form -->
    <div class="flex shrink-0 flex-nowrap items-center gap-2">
      <ExtendRuleTypeSelect
        v-model="draft.type"
        class="w-72 min-w-0 shrink"
        :label="t('type')"
      />
      <input
        v-model="draft.content"
        class="input input-sm input-bordered min-w-0 flex-1 font-mono text-xs"
        :disabled="draft.type === 'MATCH'"
        :placeholder="t('extendRuleContent')"
        :aria-label="t('extendRuleContent')"
        spellcheck="false"
        @keyup.enter="addRule"
      />
      <input
        v-model="draft.policy"
        class="input input-sm input-bordered w-40 min-w-0 shrink font-mono text-xs"
        :list="datalistId"
        :placeholder="t('policy')"
        :aria-label="t('policy')"
        spellcheck="false"
        @keyup.enter="addRule"
      />
      <input
        v-model="draft.extra"
        class="input input-sm input-bordered w-28 min-w-0 shrink font-mono text-xs"
        placeholder="no-resolve"
        :aria-label="t('extendRuleOptions')"
        spellcheck="false"
        @keyup.enter="addRule"
      />
      <button
        class="btn btn-sm btn-primary shrink-0 whitespace-nowrap"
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
    <p v-else-if="!visibleRows.length" class="text-xs opacity-50">
      {{ t('noMatchingRules') }}
    </p>
    <div
      v-else
      class="min-h-0 flex-1 overflow-auto rounded-box border border-base-content/10"
    >
      <table class="table-pin-rows table table-sm w-full">
        <thead>
          <tr>
            <th v-for="col in sortColumns" :key="col.key">
              <button
                class="cursor-pointer hover:text-primary"
                :class="{ 'text-primary': sortKey === col.key }"
                @click="onSort(col.key)"
              >
                {{ col.label }}
                <span v-if="sortKey === col.key">
                  {{ sortDir === 'asc' ? '↑' : '↓' }}
                </span>
              </button>
            </th>
            <th>{{ t('extendRuleExplains') }}</th>
            <th />
          </tr>
        </thead>
        <tbody>
          <tr
            v-for="row in pagedRows"
            :key="row.id"
            class="transition-colors hover:bg-base-content/5"
          >
            <!-- Edit mode: the whole row becomes the flex edit form -->
            <td v-if="editingId === row.id" colspan="6">
              <div class="flex items-center gap-2">
                <ExtendRuleTypeSelect
                  v-model="editBuf.type"
                  :options="editTypeOptions"
                  class="w-72 min-w-0 shrink"
                  :label="t('type')"
                />
                <input
                  v-model="editBuf.content"
                  class="input input-sm input-bordered min-w-0 flex-1 font-mono text-xs"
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
              </div>
            </td>

            <!-- Display mode -->
            <template v-else>
              <td
                v-if="row.raw != null"
                colspan="5"
                class="font-mono text-xs break-all"
              >
                {{ row.raw }}
              </td>
              <template v-else>
                <td class="font-mono text-xs font-semibold whitespace-nowrap">
                  {{ row.type }}
                </td>
                <td class="font-mono text-xs break-all">
                  {{ row.type === 'MATCH' ? '—' : row.content }}
                </td>
                <td class="font-mono text-xs whitespace-nowrap">
                  {{ row.policy }}
                </td>
                <td>
                  <span
                    v-if="row.extra"
                    class="badge badge-ghost badge-sm font-mono"
                  >
                    {{ row.extra }}
                  </span>
                </td>
                <td class="text-xs text-primary">
                  <template v-if="explainExtendRule(row)">
                    <template
                      v-for="(seg, i) in explainExtendRule(row)"
                      :key="i"
                    >
                      <strong v-if="seg.bold" class="font-bold text-primary">
                        {{ seg.text }}
                      </strong>
                      <template v-else>{{ seg.text }}</template>
                    </template>
                  </template>
                </td>
              </template>
              <td class="whitespace-nowrap">
                <div class="flex items-center justify-end gap-1">
                  <button
                    v-if="!searching"
                    class="btn btn-xs btn-ghost"
                    :disabled="realIndex(row) === 0"
                    :title="t('moveToFirst')"
                    @click="moveRuleToEdge(realIndex(row), 'first')"
                  >
                    <IconChevronsUp :size="14" />
                  </button>
                  <button
                    v-if="!searching"
                    class="btn btn-xs btn-ghost"
                    :disabled="realIndex(row) === 0"
                    :title="t('moveUp')"
                    @click="moveRule(realIndex(row), -1)"
                  >
                    <IconArrowUp :size="14" />
                  </button>
                  <button
                    v-if="!searching"
                    class="btn btn-xs btn-ghost"
                    :disabled="realIndex(row) === modelValue.length - 1"
                    :title="t('moveDown')"
                    @click="moveRule(realIndex(row), 1)"
                  >
                    <IconArrowDown :size="14" />
                  </button>
                  <button
                    v-if="!searching"
                    class="btn btn-xs btn-ghost"
                    :disabled="realIndex(row) === modelValue.length - 1"
                    :title="t('moveToLast')"
                    @click="moveRuleToEdge(realIndex(row), 'last')"
                  >
                    <IconChevronsDown :size="14" />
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
                </div>
              </td>
            </template>
          </tr>
        </tbody>
      </table>
    </div>

    <!-- Pagination (client-side, over the visible rows) -->
    <div
      v-if="showPagination"
      class="flex shrink-0 flex-wrap items-center gap-1.5"
    >
      <button
        class="btn btn-xs"
        :disabled="page === 1"
        @click="page = 1"
      >
        {{ t('pageFirst') }}
      </button>
      <button
        class="btn btn-xs"
        :disabled="page === 1"
        @click="page--"
      >
        {{ t('pagePrev') }}
      </button>
      <template v-for="(p, i) in pageList" :key="i">
        <span v-if="p === '…'" class="px-0.5 text-xs opacity-50">…</span>
        <button
          v-else
          class="btn btn-xs"
          :class="{ 'btn-primary': p === page }"
          @click="page = p"
        >
          {{ p }}
        </button>
      </template>
      <button
        class="btn btn-xs"
        :disabled="page === totalPages"
        @click="page++"
      >
        {{ t('pageNext') }}
      </button>
      <button
        class="btn btn-xs"
        :disabled="page === totalPages"
        @click="page = totalPages"
      >
        {{ t('pageLast') }}
      </button>
      <span class="ml-2 flex items-center gap-1.5 text-xs">
        {{ t('pageJump') }}
        <input
          v-model="jumpText"
          class="input input-xs input-bordered w-14 text-center"
          inputmode="numeric"
          :placeholder="String(page)"
          :aria-label="t('pageJump')"
          @keyup.enter="onJump"
          @change="onJump"
        />
      </span>
      <span class="ml-auto flex flex-nowrap items-center gap-1.5 text-xs">
        <span class="whitespace-nowrap opacity-60">
          {{ visibleRows.length }} · {{ page }}/{{ totalPages }}
        </span>
        <select
          v-model.number="pageSize"
          class="select select-xs select-bordered"
          :aria-label="t('rowsPerPage')"
        >
          <option v-for="s in PAGE_SIZES" :key="s" :value="s">
            {{ s }}
          </option>
        </select>
      </span>
    </div>
  </div>
</template>
