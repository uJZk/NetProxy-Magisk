import { test } from 'node:test';
import assert from 'node:assert/strict';
import { MessageProcessor, buildCoreCatalog, DEFAULT_CATALOG } from 'a2ui-vue';

const catalogId = 'https://a2ui.org/specification/v0_9/basic_catalog.json';

test('A2UI surfaces resolve components, data bindings and actions', async () => {
  const processor = new MessageProcessor();
  processor.setCatalogs([buildCoreCatalog(DEFAULT_CATALOG, catalogId)]);
  processor.processMessages([
    { version: 'v0.9', createSurface: { surfaceId: 'test', catalogId } },
    { version: 'v0.9', updateComponents: { surfaceId: 'test', components: [
      { id: 'root', component: 'Column', children: ['field', 'button'] },
      { id: 'field', component: 'TextField', label: '地址', value: { path: '/url' } },
      { id: 'button', component: 'Button', child: 'text', action: { event: { name: 'save' } } },
      { id: 'text', component: 'Text', text: '保存' },
    ] } },
    { version: 'v0.9', updateDataModel: { surfaceId: 'test', path: '/', value: { url: 'https://example.com' } } },
  ]);
  const root = processor.buildVueNode('test', 'root');
  assert.equal(root.properties.children.length, 2);
  const field = root.properties.children[0];
  assert.equal(processor.resolveValue(field, field.properties.value, 'test'), 'https://example.com');
  processor.setData(field, '/url', 'https://changed.example', 'test');
  assert.equal(processor.resolveValue(field, field.properties.value, 'test'), 'https://changed.example');
  let action;
  processor.onEvent((event) => { action = event.message.action; event.resolve([]); });
  await processor.getSurface('test').dispatchAction({ event: { name: 'save' } }, 'button');
  assert.equal(action.name, 'save');
  assert.equal(action.surfaceId, 'test');
  processor.processMessages([{ version: 'v0.9', deleteSurface: { surfaceId: 'test' } }]);
  assert.equal(processor.getSurface('test'), undefined);
});
