<script setup lang="ts">
import { computed } from 'vue'
import { useDynamicComponent, type VueComponentNode } from 'a2ui-vue'

const props = defineProps<{ surfaceId: string | null; component: VueComponentNode; weight: string | number }>()
const { bound } = useDynamicComponent(props)
const text = computed(() => String(bound.value.text ?? ''))
const variant = computed(() => bound.value.variant ?? props.component.properties.variant)
const tag = computed(() => /^h[1-5]$/.test(String(variant.value)) ? String(variant.value) : 'p')
const typography = computed(() => {
  switch (variant.value) {
    case 'h1': return 'text-h4'
    case 'h2': return 'text-h5'
    case 'h3': return 'text-h6'
    case 'h4': return 'text-subtitle-1'
    case 'h5': return 'text-subtitle-2'
    case 'caption': return 'text-caption'
    default: return 'text-body-2'
  }
})
const isLogContent = computed(() => props.surfaceId === 'logs' && props.component.id === 'content')
const isFeedback = computed(() => /(?:-feedback|-notice|-error)$/.test(props.component.id))
const isFeedbackError = computed(() => isFeedback.value && /^(未保存|操作失败|请输入)/.test(text.value))
</script>

<template>
  <pre v-if="isLogContent" class="material-a2ui-log" tabindex="0">{{ text }}</pre>
  <component :is="tag" v-else-if="text !== ''" class="material-a2ui-text" :class="[typography, { 'material-a2ui-feedback': isFeedback, 'material-a2ui-feedback--error': isFeedbackError }]" :role="isFeedback ? 'status' : undefined" :data-a2ui-id="isFeedback ? component.id : undefined">{{ text }}</component>
</template>

<style scoped>
.material-a2ui-text {
  margin: 0;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
.material-a2ui-feedback {
  color: rgb(var(--v-theme-on-surface-variant));
}
.material-a2ui-feedback--error {
  color: rgb(var(--v-theme-error));
}
.material-a2ui-log {
  max-height: 60vh;
  overflow: auto;
  margin: 0;
  padding: 14px;
  border-radius: 12px;
  background: rgb(var(--v-theme-surface-variant));
  color: rgb(var(--v-theme-on-surface-variant));
  font: 12px/1.5 monospace;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  -webkit-overflow-scrolling: touch;
}
</style>
