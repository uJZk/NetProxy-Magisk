<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useDynamicComponent, type VueComponentNode } from 'a2ui-vue'
import { VAutocomplete, VSelect } from 'vuetify/components'
import { useFieldsetDisabled } from './disabled'

const props = defineProps<{ surfaceId: string | null; component: VueComponentNode; weight: string | number }>()
const { bound } = useDynamicComponent(props)
const root = ref<HTMLElement | null>(null)
const { disabled, isDisabled } = useFieldsetDisabled(root)
const menu = ref(false)
watch(disabled, value => { if (value) menu.value = false })
const multiple = computed(() => (bound.value.variant ?? props.component.properties.variant) === 'multipleSelection')
const value = computed(() => {
  const items = Array.isArray(bound.value.value) ? bound.value.value : []
  return multiple.value ? items : items[0] ?? null
})
const options = computed(() => bound.value.options ?? props.component.properties.options ?? [])
const filterable = computed(() => !!(bound.value.filterable ?? props.component.properties.filterable))
const chips = computed(() => (bound.value.displayStyle ?? props.component.properties.displayStyle) === 'chips')
function update(value: unknown) {
  if (isDisabled() || typeof bound.value.setValue !== 'function') return
  bound.value.setValue(multiple.value ? (Array.isArray(value) ? value : []) : value == null ? [] : [value])
}
function setMenu(open: boolean) { menu.value = open && !isDisabled() }
</script>

<template>
  <div ref="root" class="material-a2ui-choice-picker">
    <component :is="filterable ? VAutocomplete : VSelect" :model-value="value" :items="options" item-title="label" item-value="value"
      :label="bound.label ?? bound.description" :multiple="multiple" :chips="chips" :menu="menu" :disabled="disabled"
      :error="bound.isValid === false" :error-messages="bound.validationErrors || []" variant="outlined" hide-details="auto"
      no-data-text="没有可选项" @update:menu="setMenu" @update:model-value="update" />
  </div>
</template>
