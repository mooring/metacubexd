<script setup lang="ts">
import type { ExtendRuleRow } from '~/utils/extendRule'

import { IconCheck, IconCopy } from '@tabler/icons-vue'
import { toast } from 'vue-sonner'
import { copyText } from '~/utils/clipboard'
import {
  EXTEND_RULE_DESCRIPTIONS,
  EXTEND_RULE_EXAMPLES,
  EXTEND_RULE_TYPES,
  isExtendRuleComplete,
  parseExtendRule,
  serializeExtendRule,
} from '~/utils/extendRule'

// Rules extend editor (capability-gated 'extend'), Clash Verge
// style: prepend rules run before a profile's own rules, append
// rules after them, and delete removes exact-matching rules from
// the profile's list. Without a profileName it edits the GLOBAL
// extend (the Extend page); with one it edits that profile's own
// extend (the dialog on the Profiles page), which outranks the
// global lists. Saving re-applies the active profile when affected
// so the change is live immediately.
// Each list is edited structurally — rule type, content, policy —
// through ExtendRulesSection. The Advanced toggle switches all
// three lists to raw one-rule-per-line textareas (with a floated
// copy button each) for bulk paste/editing; switching back parses
// the text into rows again, and Save works from either mode.
const props = defineProps<{
  // Set: edit this profile's extend. Unset: the global extend.
  profileName?: string
  title: string
  description: string
}>()

const { t } = useI18n()
const api = useControlApi()
const { hasFeature, ready } = useControlInfo()
const proxiesStore = useProxiesStore()

const prependRows = ref<ExtendRuleRow[]>([])
const appendRows = ref<ExtendRuleRow[]>([])
const deleteRows = ref<ExtendRuleRow[]>([])
const loading = ref(true)
const saving = ref(false)

// Policy suggestions for the editors: the builtins, then every
// group and node of the active profile — the same targets the
// agent validates extend rules against. The field stays free-text
// so a target from another profile can still be entered.
const policies = computed(() => {
  const names = proxiesStore.proxies.map((p) => p.name)
  return [...new Set(['DIRECT', 'REJECT', 'REJECT-DROP', 'PASS', ...names])]
})

const toRows = (rules: string[]) => rules.map((r) => parseExtendRule(r))
const toRules = (rows: ExtendRuleRow[]) => rows.map((r) => serializeExtendRule(r))

// Advanced (raw text) mode: the texts are derived from the rows on
// entry and parsed back into rows on exit and on save, so the rows
// stay the single source of truth.
type TextSectionKey = 'prepend' | 'append' | 'delete'
const advanced = ref(false)
const prependText = ref('')
const appendText = ref('')
const deleteText = ref('')
const copiedKey = ref<TextSectionKey | null>(null)
let copiedTimer: ReturnType<typeof setTimeout> | null = null

const rowsToText = (rows: ExtendRuleRow[]) =>
  rows.map((r) => serializeExtendRule(r)).join('\n')
const textToRows = (text: string) =>
  text
    .split('\n')
    .map((line) => line.trim())
    .filter((line) => line !== '')
    .map((line) => parseExtendRule(line))

function syncTextToRows() {
  prependRows.value = textToRows(prependText.value)
  appendRows.value = textToRows(appendText.value)
  deleteRows.value = textToRows(deleteText.value)
}

function toggleAdvanced() {
  if (!advanced.value) {
    prependText.value = rowsToText(prependRows.value)
    appendText.value = rowsToText(appendRows.value)
    deleteText.value = rowsToText(deleteRows.value)
    advanced.value = true
  } else {
    syncTextToRows()
    advanced.value = false
  }
}

const textSections = computed<
  { key: TextSectionKey; title: string; rows: number }[]
>(() => [
  { key: 'prepend', title: t('extendPrepend'), rows: 12 },
  { key: 'append', title: t('extendAppend'), rows: 6 },
  { key: 'delete', title: t('extendDelete'), rows: 6 },
])

// The three lists are shown one at a time as tabs. The rows (and
// the advanced-mode texts) live in this page, so switching tabs
// never loses edits; only a section's local view state (search,
// page, a half-typed draft) resets.
const activeTab = ref<TextSectionKey>('prepend')
const extendTabs = computed<
  { key: TextSectionKey; label: string; count: number }[]
>(() => [
  {
    key: 'prepend',
    label: t('extendTabPrepend'),
    count: prependRows.value.length,
  },
  {
    key: 'append',
    label: t('extendTabAppend'),
    count: appendRows.value.length,
  },
  {
    key: 'delete',
    label: t('extendTabDelete'),
    count: deleteRows.value.length,
  },
])

// The description's [more] link opens the rule-type reference
// table (every type with an example and its definition) in a
// dialog, so it never pushes or squeezes the rule list.
const typeReferenceRef = ref<HTMLDialogElement>()

// The Geo button (after Advanced) opens the geosite lookup dialog.
const geoSearchRef = ref<{ open: () => void }>()

function sectionText(key: TextSectionKey) {
  return key === 'prepend'
    ? prependText.value
    : key === 'append'
      ? appendText.value
      : deleteText.value
}

function setSectionText(key: TextSectionKey, value: string) {
  if (key === 'prepend') prependText.value = value
  else if (key === 'append') appendText.value = value
  else deleteText.value = value
}

async function onCopySection(key: TextSectionKey) {
  if (!(await copyText(sectionText(key)))) return
  copiedKey.value = key
  if (copiedTimer) clearTimeout(copiedTimer)
  copiedTimer = setTimeout(() => {
    copiedKey.value = null
  }, 1500)
}

onMounted(async () => {
  // Policy options come from the live proxy list; a failure there
  // only empties the suggestions, never blocks the editor.
  void proxiesStore.fetchProxies().catch(() => {})
  try {
    const ext = props.profileName
      ? await api.getProfileExtend(props.profileName)
      : await api.getExtend()
    prependRows.value = toRows(ext.prepend)
    appendRows.value = toRows(ext.append)
    deleteRows.value = toRows(ext.delete)
  } catch (e) {
    toast.error(t('extendLoadFailed'), {
      description: e instanceof Error ? e.message : String(e),
    })
  } finally {
    loading.value = false
  }
})

async function onSave() {
  if (advanced.value) syncTextToRows()
  const all = [...prependRows.value, ...appendRows.value, ...deleteRows.value]
  if (!all.every((r) => isExtendRuleComplete(r))) {
    toast.error(t('extendInvalidRule'))
    return
  }
  saving.value = true
  try {
    const body = {
      prepend: toRules(prependRows.value),
      append: toRules(appendRows.value),
      delete: toRules(deleteRows.value),
    }
    const ext = props.profileName
      ? await api.setProfileExtend(props.profileName, body)
      : await api.setExtend(body)
    // Echo back the server's cleaned lists (trimmed, empties dropped).
    prependRows.value = toRows(ext.prepend)
    appendRows.value = toRows(ext.append)
    deleteRows.value = toRows(ext.delete)
    if (advanced.value) {
      prependText.value = rowsToText(prependRows.value)
      appendText.value = rowsToText(appendRows.value)
      deleteText.value = rowsToText(deleteRows.value)
    }
    toast.success(t('extendSaved'))
  } catch (e) {
    toast.error(t('extendSaveFailed'), {
      description: e instanceof Error ? e.message : String(e),
    })
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <!-- Fills its container exactly: header/tabs fixed, the rule list
     flexes and scrolls internally; no whole-page scrollbar. -->
  <div class="flex h-full min-h-0 flex-col gap-4 overflow-hidden p-2">
    <div
      v-if="!ready || !hasFeature('extend') || loading"
      class="flex h-64 items-center justify-center"
    >
      <span class="loading loading-lg loading-ring text-primary" />
    </div>

    <template v-else>
      <div class="flex shrink-0 items-start justify-between gap-2">
        <div class="flex flex-col gap-1">
          <h1 class="text-xl font-semibold">{{ title }}</h1>
          <p class="text-sm opacity-60">
            {{ description }}
            <button
              class="link link-primary ml-1 whitespace-nowrap"
              @click="typeReferenceRef?.showModal()"
            >
              {{ t('more') }}
            </button>
          </p>
        </div>
        <div class="flex shrink-0 items-center gap-2">
          <button
            class="btn btn-sm"
            :class="{ 'btn-primary': advanced }"
            @click="toggleAdvanced"
          >
            {{ t('extendAdvanced') }}
          </button>
          <button
            v-if="hasFeature('geosite-search')"
            class="btn btn-sm"
            @click="geoSearchRef?.open()"
          >
            {{ t('extendGeo') }}
          </button>
        </div>
      </div>

      <dialog ref="typeReferenceRef" class="modal modal-middle" aria-modal="true">
        <div
          class="modal-box flex max-h-[80vh] w-[80vw] max-w-[80vw] flex-col gap-3 overflow-hidden p-4"
        >
          <div class="flex items-center justify-between gap-2">
            <h3 class="text-base font-semibold">{{ t('extendRuleExamples') }}</h3>
            <button
              class="btn btn-ghost btn-sm btn-circle"
              :aria-label="t('close')"
              @click="typeReferenceRef?.close()"
            >
              ✕
            </button>
          </div>
          <div class="overflow-y-auto rounded-box border border-base-content/10">
            <table class="table-pin-rows table table-sm w-full">
          <thead>
            <tr>
              <th>{{ t('type') }}</th>
              <th>{{ t('extendRuleContent') }}</th>
              <th>{{ t('policy') }}</th>
              <th>{{ t('extendRuleExplains') }}</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="rt in EXTEND_RULE_TYPES" :key="rt">
              <td class="font-mono font-semibold whitespace-nowrap">
                {{ rt }}
              </td>
              <td class="font-mono text-xs break-all">
                {{ EXTEND_RULE_EXAMPLES[rt]?.content || '—' }}
              </td>
              <td class="font-mono text-xs">
                {{ EXTEND_RULE_EXAMPLES[rt]?.policy }}
              </td>
              <td class="font-medium text-primary">{{ EXTEND_RULE_DESCRIPTIONS[rt] }}</td>
            </tr>
              </tbody>
            </table>
          </div>
        </div>
        <form method="dialog" class="modal-backdrop">
          <button>{{ t('close') }}</button>
        </form>
      </dialog>

      <div class="join shrink-0">
        <button
          v-for="tab in extendTabs"
          :key="tab.key"
          class="btn join-item btn-sm"
          :class="{ 'btn-primary': activeTab === tab.key }"
          @click="activeTab = tab.key"
        >
          {{ tab.label }}
          <span class="badge badge-xs">{{ tab.count }}</span>
        </button>
      </div>

      <template v-if="!advanced">
        <ExtendRulesSection
          v-if="activeTab === 'prepend'"
          v-model="prependRows"
          :title="t('extendPrepend')"
          :policies="policies"
          :datalist-id="`extend-${profileName ?? 'global'}-prepend-policies`"
        >
          <template #actions>
            <button
              class="btn btn-primary btn-sm"
              :disabled="saving"
              @click="onSave"
            >
              <span v-if="saving" class="loading loading-spinner loading-sm" />
              {{ t('save') }}
            </button>
          </template>
        </ExtendRulesSection>

        <ExtendRulesSection
          v-else-if="activeTab === 'append'"
          v-model="appendRows"
          :title="t('extendAppend')"
          :policies="policies"
          :datalist-id="`extend-${profileName ?? 'global'}-append-policies`"
        >
          <template #actions>
            <button
              class="btn btn-primary btn-sm"
              :disabled="saving"
              @click="onSave"
            >
              <span v-if="saving" class="loading loading-spinner loading-sm" />
              {{ t('save') }}
            </button>
          </template>
        </ExtendRulesSection>

        <ExtendRulesSection
          v-else
          v-model="deleteRows"
          :title="t('extendDelete')"
          :policies="policies"
          :datalist-id="`extend-${profileName ?? 'global'}-delete-policies`"
        >
          <template #actions>
            <button
              class="btn btn-primary btn-sm"
              :disabled="saving"
              @click="onSave"
            >
              <span v-if="saving" class="loading loading-spinner loading-sm" />
              {{ t('save') }}
            </button>
          </template>
        </ExtendRulesSection>
      </template>

      <template v-else>
        <div
          v-for="sec in textSections"
          v-show="activeTab === sec.key"
          :key="sec.key"
          class="flex min-h-0 flex-1 flex-col gap-2"
        >
          <div class="flex shrink-0 items-center justify-between gap-2">
            <label class="text-sm font-medium">{{ sec.title }}</label>
            <button
              class="btn btn-primary btn-sm"
              :disabled="saving"
              @click="onSave"
            >
              <span v-if="saving" class="loading loading-spinner loading-sm" />
              {{ t('save') }}
            </button>
          </div>
          <div class="relative min-h-0 flex-1">
            <textarea
              :value="sectionText(sec.key)"
              class="textarea textarea-bordered h-full w-full resize-none font-mono text-xs"
              spellcheck="false"
              @input="
                setSectionText(
                  sec.key,
                  ($event.target as HTMLTextAreaElement).value,
                )
              "
            />
            <button
              class="btn btn-ghost btn-xs absolute top-2 right-2"
              :title="t('copy')"
              @click="onCopySection(sec.key)"
            >
              <IconCheck
                v-if="copiedKey === sec.key"
                :size="14"
                class="text-success"
              />
              <IconCopy v-else :size="14" />
            </button>
          </div>
        </div>
      </template>

    </template>

    <ExtendGeoSearch ref="geoSearchRef" />
  </div>
</template>
