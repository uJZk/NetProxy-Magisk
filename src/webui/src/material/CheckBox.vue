<script setup lang="ts">
import { ref } from 'vue'
import { useDynamicComponent, type VueComponentNode } from 'a2ui-vue'
import { VSwitch } from 'vuetify/components'
import { useFieldsetDisabled } from './disabled'

const props = defineProps<{ surfaceId: string | null; component: VueComponentNode; weight: string | number }>()
const { bound } = useDynamicComponent(props)
const root = ref<HTMLElement | null>(null)
const { disabled, isDisabled } = useFieldsetDisabled(root)
function update(value: unknown) {
  if (!isDisabled() && typeof bound.value.setValue === 'function') bound.value.setValue(Boolean(value))
}
</script>

<template>
  <div ref="root" class="material-a2ui-checkbox">
    <VSwitch :model-value="!!bound.value" :label="bound.label" :disabled="disabled" :error="bound.isValid === false"
      :error-messages="bound.validationErrors || []" color="primary" hide-details="auto" @update:model-value="update" />
  </div>
</template>
