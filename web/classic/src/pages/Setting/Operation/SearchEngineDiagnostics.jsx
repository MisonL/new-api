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

import React, { useState } from 'react';
import {
  Banner,
  Button,
  Checkbox,
  Table,
  Tag,
  TextArea,
  Typography,
} from '@douyinfe/semi-ui';
import { API, showError, showInfo, showSuccess } from '../../../helpers';
import { useTranslation } from 'react-i18next';
import {
  applyDisableSelection,
  parseProbeUrls,
  parseSearchList,
  readSearxngMode,
  splitSearchList,
  withSearxngEndpoint,
} from '../../../helpers/searchSettings.js';

const { Text } = Typography;

const DISABLED_PROVIDERS_KEY = 'search_setting.disabled_providers';
const PROVIDERS_KEY = 'search_setting.providers';

// 引擎测试会逐个后端发真实请求，最坏情况接近全部后端的超时之和。
const ENGINE_TEST_TIMEOUT_MS = 130000;
const PROBE_TIMEOUT_MS = 30000;

const STATUS_COLOR = {
  ok: 'green',
  fail: 'red',
  disabled: 'grey',
};

export default function SearchEngineDiagnostics(props) {
  const { t } = useTranslation();
  const [results, setResults] = useState([]);
  const [testingAll, setTestingAll] = useState(false);
  const [testingEngine, setTestingEngine] = useState('');
  const [disableSelection, setDisableSelection] = useState({});
  const [probeUrls, setProbeUrls] = useState('');
  const [probeResults, setProbeResults] = useState([]);
  const [probing, setProbing] = useState(false);
  const [manualText, setManualText] = useState('');
  const [loadingManual, setLoadingManual] = useState(false);
  const [saving, setSaving] = useState(false);

  const currentProviders = () => props.options?.[PROVIDERS_KEY] ?? '';
  const currentDisabledProviders = () =>
    splitSearchList(
      parseSearchList(props.options?.[DISABLED_PROVIDERS_KEY] ?? ''),
    );

  const putOption = async (key, value) => {
    const res = await API.put(
      '/api/option/',
      { key, value },
      { skipErrorHandler: true },
    );
    // 后端校验失败是 HTTP 200 + success:false，axios 不会 reject。
    if (res?.data?.success === false) {
      throw new Error(res.data.message || t('保存失败，请重试'));
    }
  };

  const testing = testingAll || Boolean(testingEngine);

  const runTest = async (engines) => {
    // 任何测试在飞时都不允许再发一轮：两个在飞请求会互相清掉 loading，
    // 结果表与预选禁用项也可能来自不同批次。
    if (testing) return;
    const single = engines && engines.length > 0 ? engines[0] : '';
    if (single) {
      setTestingEngine(single);
    } else {
      setTestingAll(true);
    }
    try {
      const res = await API.post(
        '/api/option/search/test',
        single ? { engines: [single] } : {},
        { timeout: ENGINE_TEST_TIMEOUT_MS, skipErrorHandler: true },
      );
      const payload = res.data;
      if (!payload?.success) {
        showError(payload?.message || t('引擎测试失败'));
        return;
      }
      const nextResults = payload?.data?.results ?? [];
      setResults(nextResults);
      if (nextResults.length === 0) {
        showInfo(t('没有可测试的已启用引擎'));
        setDisableSelection({});
        return;
      }
      // 失败的引擎默认勾选进「应用禁用」，由管理员确认后才写入。
      const suggestions = {};
      nextResults.forEach((item) => {
        if (item.status === 'fail') {
          suggestions[item.engine] = true;
        }
      });
      setDisableSelection(suggestions);
    } catch (error) {
      showError(error?.response?.data?.message || t('引擎测试失败'));
    } finally {
      setTestingAll(false);
      setTestingEngine('');
    }
  };

  const applyDisabled = async () => {
    const selected = Object.entries(disableSelection)
      .filter(([, checked]) => checked)
      .map(([engine]) => engine);
    if (selected.length === 0) {
      showInfo(t('至少选择一个要禁用的引擎'));
      return;
    }
    const merged = Array.from(
      new Set([...currentDisabledProviders(), ...selected]),
    ).sort();
    setSaving(true);
    try {
      const serialized = JSON.stringify(merged);
      await putOption(DISABLED_PROVIDERS_KEY, serialized);
      props.onServerValueWritten?.(DISABLED_PROVIDERS_KEY, serialized);
      showSuccess(t('已写入禁用后端'));
      setDisableSelection({});
      props.refresh();
    } catch (error) {
      showError(
        error?.response?.data?.message ||
          error?.message ||
          t('保存失败，请重试'),
      );
    } finally {
      setSaving(false);
    }
  };

  const runProbe = async () => {
    const urls = parseProbeUrls(probeUrls);
    if (urls.length === 0) {
      showInfo(t('请至少填写一个实例地址'));
      return;
    }
    setProbing(true);
    try {
      const res = await API.post(
        '/api/option/search/probe',
        { urls },
        { timeout: PROBE_TIMEOUT_MS, skipErrorHandler: true },
      );
      const payload = res.data;
      if (!payload?.success) {
        showError(payload?.message || t('探测失败'));
        return;
      }
      setProbeResults(payload?.data?.results ?? []);
    } catch (error) {
      showError(error?.response?.data?.message || t('探测失败'));
    } finally {
      setProbing(false);
    }
  };

  const applyPreferredEndpoint = async (url) => {
    const mode = readSearxngMode(currentProviders());
    if (mode === '') {
      showError(t('后端 JSON 无法解析，请先修正后再设为首选'));
      return;
    }
    if (mode === 'public') {
      showInfo(
        t(
          'SearXNG 处于 public 模式，实例地址固定，设为首选不会生效；请先改为 local 或 custom',
        ),
      );
      return;
    }
    let updated;
    try {
      updated = withSearxngEndpoint(currentProviders(), url);
    } catch {
      showError(t('后端 JSON 无法解析，请先修正后再设为首选'));
      return;
    }
    setSaving(true);
    try {
      await putOption(PROVIDERS_KEY, updated);
      props.onServerValueWritten?.(PROVIDERS_KEY, updated);
      showSuccess(t('已写入首选实例地址'));
      props.refresh();
    } catch (error) {
      showError(
        error?.response?.data?.message ||
          error?.message ||
          t('保存失败，请重试'),
      );
    } finally {
      setSaving(false);
    }
  };

  const loadManual = async () => {
    setLoadingManual(true);
    try {
      const res = await API.get('/api/option/search/manual', {
        params: { topic: 'engines' },
        skipErrorHandler: true,
      });
      const payload = res.data;
      // 该端点直接返回 { topic, text }，没有 success 包装。
      if (typeof payload?.text !== 'string') {
        showError(payload?.message || t('加载失败'));
        return;
      }
      setManualText(payload.text);
    } catch (error) {
      showError(error?.response?.data?.message || t('加载失败'));
    } finally {
      setLoadingManual(false);
    }
  };

  const engineColumns = [
    {
      title: t('禁用'),
      // Semi 用 dataIndex 兜底生成列 key（`${level}-${dataIndex}`），两列都写
      // engine 会得到重复 key，React 报 "two children with the same key"。
      key: 'disable',
      dataIndex: 'disable',
      render: (_, entry) => (
        <Checkbox
          aria-label={`${t('禁用')} ${entry.engine}`}
          checked={disableSelection[entry.engine] === true}
          onChange={(eventOrValue) =>
            setDisableSelection((previous) =>
              applyDisableSelection(previous, entry.engine, eventOrValue),
            )
          }
        />
      ),
    },
    {
      title: t('引擎'),
      key: 'engine',
      dataIndex: 'engine',
      render: (value, entry) => (
        <Text code>
          {value}
          {entry.engine_used && entry.engine_used !== value
            ? ` -> ${entry.engine_used}`
            : ''}
        </Text>
      ),
    },
    {
      title: t('状态'),
      dataIndex: 'status',
      render: (value, entry) => (
        <span>
          <Tag color={STATUS_COLOR[value] || 'grey'}>{value}</Tag>
          {entry.failure_class ? ` ${entry.failure_class}` : ''}
        </span>
      ),
    },
    {
      title: t('示例'),
      dataIndex: 'sample_title',
      render: (value, entry) => value || entry.error || entry.note || '-',
    },
    {
      title: t('操作'),
      render: (_, entry) => (
        <Button
          theme='borderless'
          size='small'
          loading={testingEngine === entry.engine}
          // 正在测试的这一行不能 disabled：Semi 只在 loading && !disabled 时
          // 渲染加载态，禁掉后既无进度又无反馈。重入由 runTest 的 testing 守卫拦。
          disabled={testingAll || (testing && testingEngine !== entry.engine)}
          onClick={() => void runTest([entry.engine])}
        >
          {t('测试')}
        </Button>
      ),
    },
  ];

  const probeColumns = [
    {
      title: t('地址'),
      dataIndex: 'url',
      render: (value) => <Text code>{value}</Text>,
    },
    {
      title: t('状态'),
      dataIndex: 'ok',
      render: (value, entry) => (
        <span>
          <Tag color={value ? 'green' : 'red'}>
            {value ? t('可达') : t('不可达')}
          </Tag>
          {entry.status ? ` ${entry.status}` : ''}
          {entry.hint ? <Text type='tertiary'>{` ${entry.hint}`}</Text> : null}
        </span>
      ),
    },
    {
      title: t('延迟'),
      dataIndex: 'latency_ms',
      render: (value) => `${value} ms`,
    },
    {
      title: t('操作'),
      render: (_, entry) => (
        <Button
          theme='borderless'
          size='small'
          disabled={!entry.ok || saving}
          onClick={() => void applyPreferredEndpoint(entry.url)}
        >
          {t('设为首选')}
        </Button>
      ),
    },
  ];

  const selectedCount = Object.values(disableSelection).filter(Boolean).length;

  return (
    <div style={{ marginTop: 24 }}>
      <Text strong style={{ display: 'block', fontSize: '16px' }}>
        {t('引擎诊断')}
      </Text>
      <Text type='tertiary' style={{ display: 'block', marginTop: 4 }}>
        {t(
          '按当前配置测试引擎并探测 SearXNG 实例。测试会消耗上游配额，但不计费。',
        )}
      </Text>

      <div style={{ marginTop: 12, display: 'flex', gap: 8, flexWrap: 'wrap' }}>
        <Button
          theme='solid'
          loading={testingAll}
          // 自身 loading 时不能 disabled，否则 Semi 丢弃加载态；单引擎测试期间
          // 禁用，避免并发两批请求互相清 loading。
          disabled={Boolean(testingEngine)}
          onClick={() => void runTest()}
        >
          {t('测试全部已启用引擎')}
        </Button>
        <Button
          theme='borderless'
          loading={loadingManual}
          onClick={() => void loadManual()}
        >
          {t('显示引擎手册')}
        </Button>
      </div>

      {results.length > 0 && (
        <Table
          columns={engineColumns}
          dataSource={results}
          pagination={false}
          size='small'
          style={{ marginTop: 12 }}
          rowKey={(entry) => entry.engine}
        />
      )}

      {results.some((entry) => entry.status === 'fail') && (
        <div
          style={{
            marginTop: 12,
            display: 'flex',
            justifyContent: 'space-between',
            alignItems: 'center',
            gap: 12,
            flexWrap: 'wrap',
          }}
        >
          <Text type='tertiary'>
            {t(
              '失败的引擎已在上方预选。点击应用后才会写入 disabled_providers。',
            )}
          </Text>
          <Button
            theme='borderless'
            loading={saving}
            disabled={selectedCount === 0}
            onClick={() => void applyDisabled()}
          >
            {`${t('应用禁用')} (${selectedCount})`}
          </Button>
        </div>
      )}

      {manualText && (
        <pre
          style={{
            marginTop: 12,
            maxHeight: 320,
            overflow: 'auto',
            padding: 12,
            background: 'var(--semi-color-fill-1)',
            borderRadius: 4,
            fontSize: '12px',
            whiteSpace: 'pre-wrap',
          }}
        >
          {manualText}
        </pre>
      )}

      <div
        style={{
          marginTop: 20,
          padding: 16,
          border: '1px solid var(--semi-color-border)',
          borderRadius: 4,
        }}
      >
        <Text strong>{t('SearXNG 实例探测')}</Text>
        <Text type='tertiary' style={{ display: 'block', marginTop: 4 }}>
          {t(
            '探测候选实例地址（每行一个）。探测结果不会自动保存，需要点「设为首选」才会写入 providers.searxng。',
          )}
        </Text>
        <TextArea
          value={probeUrls}
          onChange={(value) => setProbeUrls(value)}
          placeholder='http://127.0.0.1:8888'
          rows={3}
          style={{ marginTop: 12 }}
        />
        <div style={{ marginTop: 12 }}>
          <Button
            theme='solid'
            loading={probing}
            onClick={() => void runProbe()}
          >
            {t('探测实例')}
          </Button>
        </div>
        {probeResults.length > 0 && (
          <Table
            columns={probeColumns}
            dataSource={probeResults}
            pagination={false}
            size='small'
            style={{ marginTop: 12 }}
            rowKey={(entry) => entry.url}
          />
        )}
      </div>

      <Banner
        type='info'
        description={t(
          '引擎测试与探测会以固定测试词调用上游后端，可能消耗供应商额度。它们不产生搜索计费，也不占用搜索限流。',
        )}
        bordered
        fullMode={false}
        closeIcon={null}
        style={{ marginTop: 16 }}
      />
    </div>
  );
}
