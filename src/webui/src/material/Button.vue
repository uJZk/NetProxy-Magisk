<script setup lang="ts">
import { computed, ref } from 'vue'
import { A2UiRenderer, useDynamicComponent, type VueComponentNode } from 'a2ui-vue'
import { VBtn } from 'vuetify/components'
import { useFieldsetDisabled } from './disabled'

const props = defineProps<{ surfaceId: string | null; component: VueComponentNode; weight: string | number }>()
const { bound } = useDynamicComponent(props)
const root = ref<HTMLElement | null>(null)
const { disabled, isDisabled } = useFieldsetDisabled(root)
const child = computed(() => props.component.properties.child as VueComponentNode | undefined)
const variant = computed(() => (bound.value.variant ?? props.component.properties.variant) === 'borderless' ? 'text' : 'flat')
const actionDisabled = computed(() => props.component.properties.disabled === true)
function click() {
  if (isDisabled() || actionDisabled.value || bound.value.isValid === false) return
  if (typeof bound.value.action === 'function') bound.value.action()
}
</script>

<template>
  <span ref="root" class="material-a2ui-button">
    <VBtn :variant="variant" color="primary" type="button" :disabled="disabled || actionDisabled || bound.isValid === false" @click="click">
      <A2UiRenderer v-if="child" :surface-id="surfaceId" :component="child" />
    </VBtn>
    <span v-if="bound.isValid === false && bound.validationErrors?.length" role="alert">{{ bound.validationErrors.join('，') }}</span>
  </span>
</template>

<style scoped>
.material-a2ui-button :deep(.v-btn) {
  min-height: 48px;
  padding-inline: 20px;
}
</style>
