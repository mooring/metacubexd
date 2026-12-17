<script setup lang="ts">
// Global rules extend page: the shared ExtendEditor without a
// profileName edits the global extend that applies to every
// profile. Per-profile extends live in the dialog on the Profiles
// page and outrank these lists.
const { t } = useI18n()
</script>

<template>
  <ExtendEditor :title="t('extend')" :description="t('extendDescription')" />
</template>
