<script setup lang="ts">
import type { ExtendRuleRow } from '~/utils/extendRule'

import { toast } from 'vue-sonner'
import {
  isExtendRuleComplete,
  parseExtendRule,
  serializeExtendRule,
} from '~/utils/extendRule'

// Global rules extend (capability-gated 'extend'), Clash Verge
// style: prepend rules run before every profile's own rules, append
// rules after them, and delete removes exact-matching rules from a
// profile's list. One global extend applies to all profiles; saving
// re-applies the active profile so the change is live immediately.
// Each list is edited structurally — rule type, content, policy —
// through ExtendRulesSection.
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

onMounted(async () => {
  // Policy options come from the live proxy list; a failure there
  // only empties the suggestions, never blocks the editor.
  void proxiesStore.fetchProxies().catch(() => {})
  try {
    const ext = await api.getExtend()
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
  const all = [...prependRows.value, ...appendRows.value, ...deleteRows.value]
  if (!all.every((r) => isExtendRuleComplete(r))) {
    toast.error(t('extendInvalidRule'))
    return
  }
  saving.value = true
  try {
    const ext = await api.setExtend({
      prepend: toRules(prependRows.value),
      append: toRules(appendRows.value),
      delete: toRules(deleteRows.value),
    })
    // Echo back the server's cleaned lists (trimmed, empties dropped).
    prependRows.value = toRows(ext.prepend)
    appendRows.value = toRows(ext.append)
    deleteRows.value = toRows(ext.delete)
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
  <div class="flex h-full flex-col gap-6 overflow-y-auto p-2">
    <div
      v-if="!ready || !hasFeature('extend') || loading"
      class="flex h-64 items-center justify-center"
    >
      <span class="loading loading-lg loading-ring text-primary" />
    </div>

    <template v-else>
      <div class="flex flex-col gap-1">
        <h1 class="text-xl font-semibold">{{ t('extend') }}</h1>
        <p class="text-sm opacity-60">{{ t('extendDescription') }}</p>
      </div>

      <ExtendRulesSection
        v-model="prependRows"
        :title="t('extendPrepend')"
        :policies="policies"
        datalist-id="extend-prepend-policies"
      />

      <ExtendRulesSection
        v-model="appendRows"
        :title="t('extendAppend')"
        :policies="policies"
        datalist-id="extend-append-policies"
      />

      <ExtendRulesSection
        v-model="deleteRows"
        :title="t('extendDelete')"
        :policies="policies"
        datalist-id="extend-delete-policies"
      />

      <div>
        <button
          class="btn btn-primary"
          :disabled="saving"
          @click="onSave"
        >
          <span v-if="saving" class="loading loading-spinner loading-sm" />
          {{ t('save') }}
        </button>
      </div>
    </template>
  </div>
</template>
