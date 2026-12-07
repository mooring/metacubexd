<!-- packages/ui/components/ExtendGeoSearch.vue -->
<script setup lang="ts">
import type { GeoSiteDomain } from '~/types/control'

import { IconSearch, IconX } from '@tabler/icons-vue'
import { toast } from 'vue-sonner'

// Geosite lookup dialog (capability-gated 'geosite-search'), 80vw
// wide, at most 60vh tall, centered on the page. Two search fields
// sit side by side and the FOCUSED field drives the search:
// - Domain field: on keyup the agent searches geosite.dat for the
//   typed domain; the matched geosite names show as tags and the
//   first match's domain list (all domains sharing that name) opens
//   below with pagination.
// - Geoname field: on keyup the geosite names containing the typed
//   text show as tags; clicking a tag opens its domain list with
//   pagination.
const { t } = useI18n()
const api = useControlApi()

const dialogRef = ref<HTMLDialogElement>()
const domainInputRef = ref<HTMLInputElement>()
const domainQuery = ref('')
const nameQuery = ref('')
const mode = ref<'domain' | 'geoname'>('domain')
const searching = ref(false)
const searched = ref(false)
const tags = ref<{ name: string; count: number; match?: string }[]>([])
const selectedName = ref('')
const domains = ref<GeoSiteDomain[]>([])
const total = ref(0)
const page = ref(1)
const pages = ref(1)
const pageSize = ref(50)
const loadingDomains = ref(false)
const jumpPage = ref('')

let domainTimer: ReturnType<typeof setTimeout> | null = null
let nameTimer: ReturnType<typeof setTimeout> | null = null
let searchSeq = 0

function open() {
  dialogRef.value?.showModal()
  nextTick(() => domainInputRef.value?.focus())
}

function close() {
  dialogRef.value?.close()
}

defineExpose({ open, close })

function formatAttributes(d: GeoSiteDomain) {
  return (d.attributes ?? [])
    .map((a) => {
      if (a.boolValue !== undefined) return `@${a.key}=${a.boolValue}`
      if (a.intValue !== undefined) return `@${a.key}=${a.intValue}`
      return `@${a.key}`
    })
    .join(' ')
}

async function loadDomains(targetPage: number) {
  if (!selectedName.value) return
  const name = selectedName.value
  loadingDomains.value = true
  try {
    const res = await api.getGeoSiteDomains(name, targetPage, pageSize.value)
    if (selectedName.value !== name) return
    domains.value = res.domains
    total.value = res.total
    page.value = res.page
    pages.value = res.pages
  } catch (e) {
    toast.error(t('geositeNoMatch'), {
      description: e instanceof Error ? e.message : String(e),
    })
  } finally {
    loadingDomains.value = false
  }
}

function clearResults() {
  tags.value = []
  selectedName.value = ''
  domains.value = []
  total.value = 0
}

async function runDomainSearch() {
  const domain = domainQuery.value.trim()
  const seq = ++searchSeq
  mode.value = 'domain'
  if (domain.length < 2) {
    searching.value = false
    searched.value = false
    clearResults()
    return
  }
  searching.value = true
  try {
    const res = await api.searchGeoSite(domain)
    if (seq !== searchSeq) return
    tags.value = res.matches.map((m) => ({
      name: m.name,
      count: m.count,
      match: m.match,
    }))
    searched.value = true
    const first = res.matches[0]
    if (first) {
      selectedName.value = first.name
      await loadDomains(1)
    } else {
      selectedName.value = ''
      domains.value = []
      total.value = 0
    }
  } catch (e) {
    if (seq !== searchSeq) return
    clearResults()
    searched.value = true
    toast.error(t('geositeNoMatch'), {
      description: e instanceof Error ? e.message : String(e),
    })
  } finally {
    if (seq === searchSeq) searching.value = false
  }
}

async function runNameSearch() {
  const q = nameQuery.value.trim()
  const seq = ++searchSeq
  mode.value = 'geoname'
  if (!q) {
    searching.value = false
    searched.value = false
    clearResults()
    return
  }
  searching.value = true
  try {
    const res = await api.searchGeoSiteNames(q)
    if (seq !== searchSeq) return
    tags.value = res.names.map((n) => ({ name: n.name, count: n.count }))
    searched.value = true
    // Geoname mode only lists tags — the domain list opens when a
    // tag is clicked.
    selectedName.value = ''
    domains.value = []
    total.value = 0
  } catch (e) {
    if (seq !== searchSeq) return
    clearResults()
    searched.value = true
    toast.error(t('geositeNameNoMatch'), {
      description: e instanceof Error ? e.message : String(e),
    })
  } finally {
    if (seq === searchSeq) searching.value = false
  }
}

function onDomainKeyup(e: KeyboardEvent) {
  if (domainTimer) clearTimeout(domainTimer)
  if (e.key === 'Enter') {
    void runDomainSearch()
    return
  }
  domainTimer = setTimeout(() => void runDomainSearch(), 250)
}

function onNameKeyup(e: KeyboardEvent) {
  if (nameTimer) clearTimeout(nameTimer)
  if (e.key === 'Enter') {
    void runNameSearch()
    return
  }
  nameTimer = setTimeout(() => void runNameSearch(), 250)
}

// Focusing a field makes it the active search: if it already holds
// text, its search runs again so the tags follow the focused field.
function onDomainFocus() {
  if (mode.value !== 'domain' && domainQuery.value.trim().length >= 2) {
    void runDomainSearch()
  }
  mode.value = 'domain'
}

function onNameFocus() {
  if (mode.value !== 'geoname' && nameQuery.value.trim()) {
    void runNameSearch()
  }
  mode.value = 'geoname'
}

function selectTag(name: string) {
  if (selectedName.value === name) return
  selectedName.value = name
  void loadDomains(1)
}

watch(pageSize, () => {
  if (selectedName.value) void loadDomains(1)
})

const pageList = computed<(number | '…')[]>(() => {
  if (pages.value <= 7) {
    return Array.from({ length: pages.value }, (_, i) => i + 1)
  }
  const keep = new Set([1, pages.value, page.value - 1, page.value, page.value + 1])
  const nums = [...keep]
    .filter((n) => n >= 1 && n <= pages.value)
    .sort((a, b) => a - b)
  const out: (number | '…')[] = []
  let prev = 0
  for (const n of nums) {
    if (prev && n - prev > 1) out.push('…')
    out.push(n)
    prev = n
  }
  return out
})

function goJump() {
  const n = Number.parseInt(jumpPage.value, 10)
  if (Number.isNaN(n)) return
  void loadDomains(Math.min(Math.max(1, n), pages.value))
  jumpPage.value = ''
}
</script>

<template>
  <dialog ref="dialogRef" class="modal modal-middle" aria-modal="true">
    <div
      class="modal-box flex max-h-[60vh] w-[80vw] max-w-[80vw] flex-col gap-3 overflow-hidden p-4"
    >
      <div class="flex items-center justify-between gap-2">
        <h3 class="text-base font-semibold">{{ t('geositeSearch') }}</h3>
        <button class="btn btn-ghost btn-sm" :title="t('cancel')" @click="close">
          <IconX :size="16" />
        </button>
      </div>

      <div class="flex items-start gap-2">
        <div class="relative flex-1">
          <IconSearch
            :size="16"
            class="pointer-events-none absolute top-1/2 left-3 -translate-y-1/2 opacity-50"
          />
          <input
            ref="domainInputRef"
            v-model="domainQuery"
            class="input input-bordered input-sm w-full pl-9 font-mono text-xs"
            :placeholder="t('geositeDomainPlaceholder')"
            :aria-label="t('geositeDomain')"
            spellcheck="false"
            @focus="onDomainFocus"
            @keyup="onDomainKeyup"
          />
        </div>
        <div class="relative flex-1">
          <IconSearch
            :size="16"
            class="pointer-events-none absolute top-1/2 left-3 -translate-y-1/2 opacity-50"
          />
          <input
            v-model="nameQuery"
            class="input input-bordered input-sm w-full pl-9 font-mono text-xs"
            :placeholder="t('geositeNamePlaceholder')"
            :aria-label="t('geositeNamePlaceholder')"
            spellcheck="false"
            @focus="onNameFocus"
            @keyup="onNameKeyup"
          />
          <span
            v-if="searching"
            class="loading loading-spinner loading-xs absolute top-1/2 right-3 -translate-y-1/2"
          />
        </div>
      </div>

      <p v-if="searched && !tags.length" class="text-xs opacity-60">
        {{ mode === 'domain' ? t('geositeNoMatch') : t('geositeNameNoMatch') }}
      </p>

      <div v-if="tags.length" class="flex flex-wrap items-center gap-1.5">
        <button
          v-for="tag in tags"
          :key="tag.name"
          class="btn btn-xs"
          :class="{ 'btn-primary': selectedName === tag.name }"
          @click="selectTag(tag.name)"
        >
          {{ tag.name }}
          <span class="badge badge-xs">{{ tag.count }}</span>
          <span v-if="tag.match" class="opacity-60">{{ tag.match }}</span>
        </button>
      </div>

      <div
        v-if="selectedName"
        class="min-h-0 flex-1 overflow-y-auto rounded-box border border-base-content/10"
      >
        <table class="table table-sm w-full">
          <thead>
            <tr>
              <th>{{ t('type') }}</th>
              <th>{{ t('geositeDomain') }}</th>
              <th>{{ t('geositeAttributes') }}</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="(d, i) in domains" :key="i">
              <td class="font-mono text-xs whitespace-nowrap">
                {{ d.typeName }}
              </td>
              <td class="font-mono text-xs break-all">{{ d.value }}</td>
              <td class="font-mono text-xs">{{ formatAttributes(d) }}</td>
            </tr>
          </tbody>
        </table>
        <div
          v-if="loadingDomains"
          class="flex items-center justify-center py-4"
        >
          <span class="loading loading-ring loading-md text-primary" />
        </div>
      </div>

      <div
        v-if="selectedName"
        class="flex flex-wrap items-center gap-1.5"
      >
        <button
          class="btn btn-xs"
          :disabled="page === 1"
          @click="loadDomains(1)"
        >
          {{ t('pageFirst') }}
        </button>
        <button
          class="btn btn-xs"
          :disabled="page === 1"
          @click="loadDomains(page - 1)"
        >
          {{ t('pagePrev') }}
        </button>
        <template v-for="(p, i) in pageList" :key="i">
          <span v-if="p === '…'" class="px-0.5 text-xs opacity-50">…</span>
          <button
            v-else
            class="btn btn-xs"
            :class="{ 'btn-primary': p === page }"
            @click="loadDomains(p)"
          >
            {{ p }}
          </button>
        </template>
        <button
          class="btn btn-xs"
          :disabled="page === pages"
          @click="loadDomains(page + 1)"
        >
          {{ t('pageNext') }}
        </button>
        <button
          class="btn btn-xs"
          :disabled="page === pages"
          @click="loadDomains(pages)"
        >
          {{ t('pageLast') }}
        </button>
        <input
          v-model="jumpPage"
          class="input input-xs input-bordered w-16"
          :placeholder="t('pageJump')"
          :aria-label="t('pageJump')"
          inputmode="numeric"
          @keyup.enter="goJump"
        />
        <span class="ml-auto flex items-center gap-1.5 text-xs whitespace-nowrap">
          <span class="opacity-60">{{ total }} · {{ page }}/{{ pages }}</span>
          <select
            v-model.number="pageSize"
            class="select select-bordered select-xs w-16"
            :aria-label="t('rowsPerPage')"
          >
            <option v-for="n in [10, 20, 30, 40, 50]" :key="n" :value="n">
              {{ n }}
            </option>
          </select>
        </span>
      </div>
    </div>
    <form method="dialog" class="modal-backdrop">
      <button>{{ t('cancel') }}</button>
    </form>
  </dialog>
</template>
