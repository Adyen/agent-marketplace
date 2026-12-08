<script setup lang="ts" generic="Entry">
import { computed, ref, watch } from 'vue'

const props = defineProps<{
  items: readonly Entry[]
  label: string
}>()

const pageSize = 256
const page = ref(0)
const start = computed(() => page.value * pageSize)
const end = computed(() => Math.min(start.value + pageSize, props.items.length))
const entries = computed(() => props.items.slice(start.value, end.value))

watch(() => props.items, () => {
  page.value = 0
})
</script>

<template>
  <slot :entries="entries" :start="start" />
  <div v-if="items.length > pageSize" class="mt-4 flex flex-wrap items-center justify-between gap-2">
    <p role="status" aria-live="polite" class="text-sm text-muted">
      Showing {{ start + 1 }}-{{ end }} of {{ items.length }}
    </p>
    <div class="flex flex-wrap gap-2">
      <button
        type="button"
        :aria-label="`Previous ${label}`"
        :disabled="page === 0"
        class="inline-flex min-h-8 items-center justify-center rounded border border-default px-3 py-1 text-sm font-medium text-primary hover:bg-(--am-color-bg-subtle) focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-primary disabled:cursor-not-allowed disabled:opacity-50"
        @click="page = Math.max(0, page - 1)"
      >
        Previous
      </button>
      <button
        type="button"
        :aria-label="`Next ${label}`"
        :disabled="end >= items.length"
        class="inline-flex min-h-8 items-center justify-center rounded border border-default px-3 py-1 text-sm font-medium text-primary hover:bg-(--am-color-bg-subtle) focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-primary disabled:cursor-not-allowed disabled:opacity-50"
        @click="page = Math.min(page + 1, Math.ceil(items.length / pageSize) - 1)"
      >
        Next
      </button>
    </div>
  </div>
</template>
