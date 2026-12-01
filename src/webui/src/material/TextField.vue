<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useDynamicComponent, type VueComponentNode } from 'a2ui-vue'
import { VTextField, VTextarea } from 'vuetify/components'
import { useFieldsetDisabled } from './disabled'

const props = defineProps<{ surfaceId: string | null; component: VueComponentNode; weight: string | number }>()
const { bound } = useDynamicComponent(props)
const root = ref<HTMLElement | null>(null)
const { disabled, isDisabled } = useFieldsetDisabled(root)
const variant = computed(() => bound.value.variant ?? props.component.properties.variant)
const value = computed(() => String(bound.value.value ?? ''))
const isPem = computed(() => props.surfaceId === 'mitm' && ['certificate', 'private-key'].includes(props.component.id))
const isJsonResponse = computed(() => props.surfaceId === 'mitm' && /^route-.*-body$/.test(props.component.id))
const maxHeight = ref(0)
function updateMaxHeight() { maxHeight.value = Math.floor(window.innerHeight * (isPem.value ? 0.4 : 2 / 3)) }
onMounted(() => {
  if (isPem.value || isJsonResponse.value) {
    updateMaxHeight()
    window.addEventListener('resize', updateMaxHeight)
  }
})
onBeforeUnmount(() => window.removeEventListener('resize', updateMaxHeight))
const errors = computed(() => {
  const result = [...(bound.value.validationErrors ?? [])]
  const pattern = bound.value.validationRegexp ?? props.component.properties.validationRegexp
  if (pattern && value.value) {
    try { if (!new RegExp(pattern).test(value.value)) result.push('格式无效') } catch { /* 忽略无效的校验表达式。 */ }
  }
  return result
})
function update(value: string | null) {
  if (!isDisabled() && typeof bound.value.setValue === 'function') bound.value.setValue(value ?? '')
}
</script>

<template>
  <div ref="root" class="material-a2ui-text-field">
    <VTextarea v-if="variant === 'longText'" :model-value="value" :label="bound.label" :disabled="disabled"
      :error="bound.isValid === false || errors.length > 0" :error-messages="errors" variant="outlined"
      :rows="isPem ? 2 : 5" :max-height="maxHeight || undefined"
      autocomplete="off" hide-details="auto" auto-grow @update:model-value="update" />
    <VTextField v-else :model-value="value" :label="bound.label" :disabled="disabled"
      :type="variant === 'number' ? 'number' : variant === 'obscured' ? 'password' : 'text'"
      :error="bound.isValid === false || errors.length > 0" :error-messages="errors" variant="outlined"
      autocomplete="off" hide-details="auto" @update:model-value="update" />
  </div>
</template>
