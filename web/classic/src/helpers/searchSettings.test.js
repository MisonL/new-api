/*
Copyright (C) 2025 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/

import test from 'node:test';
import assert from 'node:assert/strict';

import {
  diffSearchOptionValues,
  hasSearchOptionValues,
  mergeSearchOptionValues,
  parseProbeUrls,
  readCheckboxChecked,
  parseSearchOptionValues,
  searchOptionKey,
  serializeSearchOptionValues,
  splitSearchList,
  withSearxngEndpoint,
} from './searchSettings.js';

const RAW_OPTIONS = {
  'search_setting.enabled': 'false',
  'search_setting.max_results': '8',
  'search_setting.provider_order': '["bing","ddg"]',
  'search_setting.platforms': '[]',
  'search_setting.provider': 'searxng',
  'search_setting.providers':
    '{"searxng":{"endpoint":"http://127.0.0.1:8888"}}',
  'search_setting.fetch_cookie_map_env': '',
};

test('option values are parsed into the types the form edits', () => {
  const values = parseSearchOptionValues(RAW_OPTIONS);
  assert.equal(values['search_setting.enabled'], false);
  assert.equal(values['search_setting.max_results'], 8);
  assert.equal(values['search_setting.provider_order'], 'bing, ddg');
  assert.equal(values['search_setting.platforms'], '');
  assert.equal(values['search_setting.provider'], 'searxng');
  assert.equal(
    values['search_setting.providers'],
    '{"searxng":{"endpoint":"http://127.0.0.1:8888"}}',
  );
});

test('missing options fall back to the type default instead of undefined', () => {
  const values = parseSearchOptionValues({});
  assert.equal(values['search_setting.enabled'], false);
  assert.equal(values['search_setting.max_results'], 0);
  assert.equal(values['search_setting.provider_order'], '');
  assert.equal(values['search_setting.provider'], '');
});

test('serialization uses the wire format the option API accepts', () => {
  const serialized = serializeSearchOptionValues({
    'search_setting.enabled': true,
    'search_setting.max_results': 8,
    'search_setting.provider_order': 'bing, ddg',
    'search_setting.platforms': '',
    'search_setting.provider': 'searxng',
    'search_setting.providers': '{}',
    'search_setting.timeout_ms': 30000,
  });
  assert.equal(serialized['search_setting.enabled'], 'true');
  assert.equal(serialized['search_setting.max_results'], '8');
  assert.equal(serialized['search_setting.provider_order'], '["bing","ddg"]');
  assert.equal(serialized['search_setting.platforms'], '[]');
  assert.equal(serialized['search_setting.provider'], 'searxng');
  assert.equal(serialized['search_setting.providers'], '{}');
  assert.equal(serialized['search_setting.timeout_ms'], '30000');
});

test('reformatting a list is not a change', () => {
  const baseline = parseSearchOptionValues(RAW_OPTIONS);
  const current = { ...baseline, 'search_setting.provider_order': 'bing,ddg' };
  assert.deepEqual(diffSearchOptionValues(baseline, current), []);
});

test('a changed list is reported with its option key and JSON payload', () => {
  const baseline = parseSearchOptionValues(RAW_OPTIONS);
  const current = {
    ...baseline,
    'search_setting.provider_order': 'bing, ddg, tavily',
  };
  assert.deepEqual(diffSearchOptionValues(baseline, current), [
    {
      key: searchOptionKey('provider_order'),
      value: '["bing","ddg","tavily"]',
    },
  ]);
});

test('flipping a switch and editing a number are both reported', () => {
  const baseline = parseSearchOptionValues(RAW_OPTIONS);
  const current = {
    ...baseline,
    'search_setting.enabled': true,
    'search_setting.max_results': 12,
  };
  const updates = diffSearchOptionValues(baseline, current);
  assert.deepEqual(updates.map((update) => update.key).sort(), [
    'search_setting.enabled',
    'search_setting.max_results',
  ]);
  assert.equal(
    updates.find((update) => update.key === 'search_setting.enabled').value,
    'true',
  );
  assert.equal(
    updates.find((update) => update.key === 'search_setting.max_results').value,
    '12',
  );
});

test('list entries split on commas and newlines and drop blanks', () => {
  assert.deepEqual(splitSearchList(' bing, ddg \n\ntavily ,'), [
    'bing',
    'ddg',
    'tavily',
  ]);
  assert.deepEqual(splitSearchList(''), []);
});

test('setting the preferred searxng endpoint keeps the other providers', () => {
  const updated = withSearxngEndpoint(
    '{"bing":{"bing_market":"zh-CN"}}',
    'http://127.0.0.1:9999',
  );
  const parsed = JSON.parse(updated);
  assert.equal(parsed.bing.bing_market, 'zh-CN');
  assert.equal(parsed.searxng.endpoint, 'http://127.0.0.1:9999');
  assert.equal(parsed.searxng.searxng_mode, 'local');
});

test('an existing searxng mode survives the endpoint write', () => {
  const updated = withSearxngEndpoint(
    '{"searxng":{"searxng_mode":"custom","endpoints":["http://a"]}}',
    'http://127.0.0.1:9999',
  );
  const parsed = JSON.parse(updated);
  assert.equal(parsed.searxng.searxng_mode, 'custom');
  assert.deepEqual(parsed.searxng.endpoints, ['http://a']);
  assert.equal(parsed.searxng.endpoint, 'http://127.0.0.1:9999');
});

test('an unparsable providers JSON is refused instead of being dropped', () => {
  assert.throws(() => withSearxngEndpoint('{oops', 'http://127.0.0.1:9999'));
  assert.throws(() => withSearxngEndpoint('[]', 'http://127.0.0.1:9999'));
});

// Semi 独立 Checkbox 的 onChange 收到的是事件对象（{ target: { checked } }），
// 不是布尔值。处理器写成 (checked) => checked === true 会永远是 false，勾选框
// 永远勾不上，「应用禁用」的计数也一直是 0。
test('readCheckboxChecked reads the checked flag off the Semi event object', () => {
  assert.equal(readCheckboxChecked({ target: { checked: true } }), true);
  assert.equal(readCheckboxChecked({ target: { checked: false } }), false);
  assert.equal(readCheckboxChecked({ target: { checked: 'true' } }), true);
  assert.equal(readCheckboxChecked({ target: { checked: 1 } }), true);
});

test('readCheckboxChecked treats bare booleans and junk as checked or not', () => {
  assert.equal(readCheckboxChecked(true), true);
  assert.equal(readCheckboxChecked(false), false);
  assert.equal(readCheckboxChecked(undefined), false);
  assert.equal(readCheckboxChecked(null), false);
  assert.equal(readCheckboxChecked({}), false);
});

// 引擎诊断写入 disabled_providers / providers 后会调用 props.refresh()，
// 父组件用服务端返回值替换整个 options。如果直接覆盖，管理员在设置表单里
// 尚未保存的编辑会被静默丢弃。刷新时必须保留「相对上一份基线有改动」的字段。
test('an option refresh keeps unsaved edits and takes server values elsewhere', () => {
  const baseline = parseSearchOptionValues(RAW_OPTIONS);
  const current = { ...baseline, 'search_setting.max_results': 12 };
  const next = parseSearchOptionValues({
    ...RAW_OPTIONS,
    'search_setting.max_results': '9',
    'search_setting.provider': 'bing',
  });

  const merged = mergeSearchOptionValues(current, baseline, next);
  assert.equal(merged['search_setting.max_results'], 12);
  assert.equal(merged['search_setting.provider'], 'bing');
});

test('without pending edits an option refresh takes every server value', () => {
  const baseline = parseSearchOptionValues(RAW_OPTIONS);
  const next = parseSearchOptionValues({
    ...RAW_OPTIONS,
    'search_setting.max_results': '9',
  });

  const merged = mergeSearchOptionValues({ ...baseline }, baseline, next);
  assert.equal(merged['search_setting.max_results'], 9);
  assert.equal(merged['search_setting.platforms'], '');
});

// 探测地址逐行填写，重复行或尾斜杠写法会让后端返回同一个 URL 两次，
// 撞上 React 的 row key。这里统一去重（尾斜杠归一）。
test('probe URLs are trimmed, deduped and blank lines dropped', () => {
  assert.deepEqual(
    parseProbeUrls(' http://a:8080 \n\nhttp://a:8080/\nhttp://b\n'),
    ['http://a:8080', 'http://b'],
  );
  assert.deepEqual(parseProbeUrls(''), []);
});

// 父组件在首次拉取选项前传下来的是默认 inputs（不含 search_setting.*）。
// 这个阶段 Semi InputNumber 会把 0 夹到 min 并回调 onChange，看起来像用户
// 编辑；首次真正收到选项时必须无条件覆盖，不能走「保留未保存编辑」的合并。
test('option values count as loaded only when the map carries search keys', () => {
  assert.equal(hasSearchOptionValues(undefined), false);
  assert.equal(hasSearchOptionValues({}), false);
  assert.equal(hasSearchOptionValues({ TopUpLink: '' }), false);
  assert.equal(
    hasSearchOptionValues({ 'search_setting.enabled': 'false' }),
    true,
  );
});
