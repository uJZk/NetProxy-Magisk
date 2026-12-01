import { onBeforeUnmount, onMounted, ref, type Ref } from 'vue'

// Vuetify 的菜单可以脱离 fieldset 渲染，因此显式同步其禁用状态。
export function useFieldsetDisabled(root: Ref<HTMLElement | null>) {
  const disabled = ref(false)
  let observer: MutationObserver | undefined
  const isDisabled = () => !!root.value?.closest('fieldset:disabled')
  const sync = () => { disabled.value = isDisabled() }
  onMounted(() => {
    sync()
    const fieldset = root.value?.closest('fieldset')
    if (fieldset) {
      observer = new MutationObserver(sync)
      observer.observe(fieldset, { attributes: true, attributeFilter: ['disabled'] })
    }
  })
  onBeforeUnmount(() => observer?.disconnect())
  return { disabled, isDisabled }
}
