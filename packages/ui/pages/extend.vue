<script setup lang="ts">
import { toast } from 'vue-sonner'

// Global rules extend (capability-gated 'extend'), Clash Verge style:
// prepend rules run before every profile's own rules, append rules
// after them, and delete removes exact-matching rules from a
// profile's list. One global extend applies to all profiles; saving
// re-applies the active profile so the change is live immediately.
const { t } = useI18n()
const api = useControlApi()
const { hasFeature, ready } = useControlInfo()

const prepend = ref('')
const append = ref('')
const del = ref('')
const loading = ref(true)
const saving = ref(false)

const toText = (rules: string[]) => rules.join('\n')
const toRules = (text: string) =>
  text
    .split('\n')
    .map((line) => line.trim())
    .filter((line) => line !== '')

onMounted(async () => {
  try {
    const ext = await api.getExtend()
    prepend.value = toText(ext.prepend)
    append.value = toText(ext.append)
    del.value = toText(ext.delete)
  } catch (e) {
    toast.error(t('extendLoadFailed'), {
      description: e instanceof Error ? e.message : String(e),
    })
  } finally {
    loading.value = false
  }
})

async function onSave() {
  saving.value = true
  try {
    const ext = await api.setExtend({
      prepend: toRules(prepend.value),
      append: toRules(append.value),
      delete: toRules(del.value),
    })
    // Echo back the server's cleaned lists (trimmed, empties dropped).
    prepend.value = toText(ext.prepend)
    append.value = toText(ext.append)
    del.value = toText(ext.delete)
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

      <div class="flex flex-col gap-2">
        <label class="text-sm font-medium">{{ t('extendPrepend') }}</label>
        <textarea
          v-model="prepend"
          class="textarea textarea-bordered w-full font-mono text-xs"
          rows="12"
          spellcheck="false"
          placeholder="IP-CIDR,192.168.0.0/24,DIRECT,no-resolve"
        />
      </div>

      <div class="flex flex-col gap-2">
        <label class="text-sm font-medium">{{ t('extendAppend') }}</label>
        <textarea
          v-model="append"
          class="textarea textarea-bordered w-full font-mono text-xs"
          rows="6"
          spellcheck="false"
        />
      </div>

      <div class="flex flex-col gap-2">
        <label class="text-sm font-medium">{{ t('extendDelete') }}</label>
        <textarea
          v-model="del"
          class="textarea textarea-bordered w-full font-mono text-xs"
          rows="6"
          spellcheck="false"
        />
      </div>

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
