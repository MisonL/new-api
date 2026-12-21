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

import React, { useEffect, useRef, useState } from 'react';
import {
  Banner,
  Button,
  Col,
  Form,
  Row,
  Spin,
  Typography,
} from '@douyinfe/semi-ui';
import { API, showError, showSuccess, showWarning } from '../../../helpers';
import { useTranslation } from 'react-i18next';
import {
  diffSearchOptionValues,
  hasSearchOptionValues,
  mergeSearchOptionValues,
  parseSearchOptionValue,
  parseSearchOptionValues,
  searchOptionKey,
} from '../../../helpers/searchSettings.js';
import SearchEngineDiagnostics from './SearchEngineDiagnostics';

const { Text } = Typography;

export default function SettingsSearch(props) {
  const { t } = useTranslation();
  const refForm = useRef();
  const [inputs, setInputs] = useState({});
  const [baseline, setBaseline] = useState({});
  const [loading, setLoading] = useState(false);

  const switchFields = [
    {
      name: 'enabled',
      label: t('启用搜索'),
      hint: t('总开关。关闭后所有搜索端点与 Claude 边车都不生效。'),
    },
    {
      name: 'enable_search_api',
      label: t('原生搜索 API'),
      hint: t('开放 /v1/search、/v1/search/platform 与 /v1/search/manual。'),
    },
    {
      name: 'enable_video_search',
      label: t('视频搜索'),
      hint: t('开放 /v1/search/video（Bing / DDG 视频接口）。'),
    },
    {
      name: 'allow_fetch',
      label: t('允许抓取'),
      hint: t('开放全部抓取端点（/v1/search/fetch 与客户端协议抓取）。'),
    },
    {
      name: 'enable_coding_endpoints',
      label: t('Coding 端点'),
      hint: t('开放 /coding/v1/search 与 /coding/v1/fetch（Kimi 协议）。'),
    },
    {
      name: 'enable_worker_endpoints',
      label: t('Worker 端点'),
      hint: t(
        '开放 /v1/code/sessions/*/worker/web-search 与 web-fetch（Claude Code 协议）。',
      ),
    },
    {
      name: 'enable_codex_standalone',
      label: t('Codex 独立端点'),
      hint: t('开放 /v1/alpha/search（Codex 协议）。'),
    },
    {
      name: 'enable_anthropic_sidecar',
      label: t('Claude 边车'),
      hint: t('在 /v1/messages 上本地应答内置 web_search 边车请求。'),
    },
    {
      name: 'cache_enabled',
      label: t('响应缓存'),
      hint: t('进程内 LRU 缓存。多租户部署建议关闭。'),
    },
    {
      name: 'fetch_allow_private',
      label: t('抓取私有地址'),
      hint: t(
        '显式允许抓取内网与回环地址。协议、端口白名单与 5 跳上限仍然生效。',
      ),
    },
    {
      name: 'fetch_cookie_enabled',
      label: t('抓取 Cookie 表'),
      hint: t('抓取请求带上按域名区分的 Cookie 表（从配置的环境变量读取）。'),
    },
  ];

  const backendFields = [
    {
      name: 'provider',
      label: t('首选后端'),
      hint: t('29 个受支持后端之一，或 auto / multi。'),
    },
    {
      name: 'provider_order',
      label: t('回退顺序'),
      hint: t('首选后端失败后依次尝试的后端 id，逗号分隔。'),
    },
    {
      name: 'disabled_providers',
      label: t('禁用后端'),
      hint: t('回退链永不使用的后端 id，逗号分隔。'),
    },
    {
      name: 'explicit_engine_allowlist',
      label: t('显式引擎白名单'),
      hint: t('客户端请求可以显式指定、回退链之外的后端 id。'),
    },
    {
      name: 'platforms',
      label: t('平台'),
      hint: t(
        '平台 id，逗号分隔：github、v2ex、bilibili、reddit、hn、stackoverflow、wikipedia、npm、youtube、vimeo。',
      ),
    },
    {
      name: 'fallback_on',
      label: t('回退触发条件'),
      hint: t(
        '触发回退的失败类别：quota、auth、bot-wall、transient、invalid-response、unknown。',
      ),
    },
  ];

  const requestFields = [
    {
      name: 'language',
      label: t('语言'),
      hint: t('传给后端的语言偏好，例如 zh 或 en。'),
    },
    {
      name: 'billing_tool_name',
      label: t('计费工具名'),
      hint: t(
        '搜索计费使用的工具价格键，例如 web_search。该键必须存在于工具定价中。',
      ),
    },
    {
      name: 'max_results',
      label: t('结果条数上限'),
      hint: t('单次后端查询返回的结果条数上限（1-20）。'),
      number: true,
      min: 1,
      max: 20,
    },
    {
      name: 'timeout_ms',
      label: t('单后端超时（毫秒）'),
      hint: t('单个后端的搜索超时（500-60000）。'),
      number: true,
      min: 500,
      max: 60000,
    },
    {
      name: 'total_timeout_ms',
      label: t('回退链总预算（毫秒）'),
      hint: t('整条回退链的硬预算（1000-120000）。'),
      number: true,
      min: 1000,
      max: 120000,
    },
    {
      name: 'multi_max_engines',
      label: t('multi 并发引擎数'),
      hint: t('multi 模式下的并发引擎数（1-10）。'),
      number: true,
      min: 1,
      max: 10,
    },
    {
      name: 'cache_ttl_minutes',
      label: t('缓存有效期（分钟）'),
      hint: t('缓存条目有效期（0-5），0 表示不缓存。'),
      number: true,
      min: 0,
      max: 5,
    },
  ];

  const fetchFields = [
    {
      name: 'fetch_cookie_groups',
      label: t('Cookie 分组'),
      hint: t('允许使用抓取 Cookie 表的用户分组，留空表示都不允许。'),
    },
    {
      name: 'fetch_user_agent',
      label: t('抓取 User-Agent'),
      hint: t('抓取请求的 User-Agent，留空使用内置浏览器 UA。'),
    },
    {
      name: 'fetch_referer',
      label: t('抓取 Referer'),
      hint: t('抓取请求的 Referer，留空表示不发送。'),
    },
    {
      name: 'fetch_cookie_map_env',
      label: t('Cookie 表环境变量'),
      hint: t('存放按域名 Cookie 表的环境变量名（只填名字，不填内容）。'),
    },
    {
      name: 'fetch_timeout_ms',
      label: t('抓取超时（毫秒）'),
      hint: t('单次抓取的整体超时（1000-60000）。'),
      number: true,
      min: 1000,
      max: 60000,
    },
    {
      name: 'max_fetch_chars',
      label: t('抓取字符上限'),
      hint: t('抓取输出的默认字符上限（1-60000）。'),
      number: true,
      min: 1,
      max: 60000,
    },
  ];

  useEffect(() => {
    // 首次加载与后续刷新走同一合并路径：按「相对基线是否有改动」保留管理员
    // 编辑。Semi 2.104 的 InputNumber 挂载时以 '' 通知，序列化结果与空基线的
    // '0' 相同，不会产生伪编辑；首次拉取失败后恢复时也能保住已输入的内容。
    if (!hasSearchOptionValues(props.options)) return;
    const nextValues = parseSearchOptionValues(props.options);
    const merged = mergeSearchOptionValues(inputs, baseline, nextValues);
    setInputs(merged);
    setBaseline(nextValues);
    refForm.current?.setValues(merged);
  }, [props.options]);

  const handleFieldChange = (key) => (value) => {
    setInputs((current) => ({ ...current, [key]: value }));
  };

  // 引擎诊断可能直接写 disabled_providers / providers。写入成功后把表单里该键的
  // 草稿替换成刚写入的值，避免下次 refresh 的合并把旧草稿保留下来、再在保存时
  // 把诊断的写入覆盖回去。
  const handleServerValueWritten = (key, value) => {
    setInputs((current) => ({
      ...current,
      [key]: parseSearchOptionValue(key, value),
    }));
  };

  const onSubmit = async () => {
    const updates = diffSearchOptionValues(baseline, inputs);
    if (updates.length === 0) {
      showWarning(t('你似乎并没有修改什么'));
      return;
    }
    setLoading(true);
    const applied = [];
    try {
      for (const update of updates) {
        const res = await API.put(
          '/api/option/',
          { key: update.key, value: update.value },
          { skipErrorHandler: true },
        );
        // 校验失败走 HTTP 200 + success:false（后端 common.ApiError），axios
        // 不会 reject，必须自己判，否则被拒的配置也提示保存成功。
        if (res?.data?.success === false) {
          throw new Error(res.data.message || t('保存失败，请重试'));
        }
        applied.push(update);
      }
      showSuccess(t('保存成功'));
      props.refresh();
    } catch (error) {
      const detail =
        error?.response?.data?.message ||
        error?.message ||
        t('保存失败，请重试');
      if (applied.length > 0) {
        showError(
          t('已保存 {{count}} 项，保存 {{key}} 失败：{{detail}}', {
            count: applied.length,
            key: updates[applied.length]?.key ?? '',
            detail,
          }),
        );
      } else {
        showError(detail);
      }
      props.refresh();
    } finally {
      setLoading(false);
    }
  };

  const renderSwitch = (item) => (
    <Col xs={24} sm={12} md={8} key={item.name}>
      <Form.Switch
        field={searchOptionKey(item.name)}
        label={item.label}
        size='default'
        onChange={handleFieldChange(searchOptionKey(item.name))}
        extraText={item.hint}
      />
    </Col>
  );

  const renderField = (item) => (
    <Col xs={24} sm={12} md={8} key={item.name}>
      {item.number ? (
        <Form.InputNumber
          field={searchOptionKey(item.name)}
          label={item.label}
          min={item.min}
          max={item.max}
          step={1}
          style={{ width: '100%' }}
          onChange={handleFieldChange(searchOptionKey(item.name))}
          extraText={item.hint}
        />
      ) : (
        <Form.Input
          field={searchOptionKey(item.name)}
          label={item.label}
          style={{ width: '100%' }}
          onChange={handleFieldChange(searchOptionKey(item.name))}
          extraText={item.hint}
        />
      )}
    </Col>
  );

  return (
    <Spin spinning={loading}>
      <Form
        getFormApi={(formAPI) => (refForm.current = formAPI)}
        style={{ marginBottom: 15 }}
      >
        <Form.Section text={t('搜索后端')}>
          <Banner
            type='info'
            description={t(
              '内置搜索是网关自建的多后端搜索能力。关闭总开关后所有搜索端点与 Claude 边车都不生效；密钥只填环境变量名，不填密钥本身。',
            )}
            bordered
            fullMode={false}
            closeIcon={null}
            style={{ marginBottom: 16 }}
          />

          <Text strong>{t('功能开关')}</Text>
          <Row gutter={16} style={{ marginTop: 8 }}>
            {switchFields.map(renderSwitch)}
          </Row>

          <Text strong style={{ display: 'block', marginTop: 20 }}>
            {t('后端与回退链')}
          </Text>
          <Row gutter={16} style={{ marginTop: 8 }}>
            {backendFields.map(renderField)}
          </Row>

          <Text strong style={{ display: 'block', marginTop: 20 }}>
            {t('请求参数与计费')}
          </Text>
          <Row gutter={16} style={{ marginTop: 8 }}>
            {requestFields.map(renderField)}
            <Col xs={24} sm={12} md={8}>
              <Form.Select
                field={searchOptionKey('unmatched_tool_policy')}
                label={t('未匹配工具策略')}
                style={{ width: '100%' }}
                onChange={handleFieldChange(
                  searchOptionKey('unmatched_tool_policy'),
                )}
                extraText={t(
                  '请求带 web_search 工具但不是边车调用时的处理方式。原生 Claude / AWS / Vertex 渠道始终透传工具。',
                )}
              >
                <Form.Select.Option value='reject'>
                  {t('边车形状不完整时返回 400')}
                </Form.Select.Option>
                <Form.Select.Option value='strip'>
                  {t('去掉工具后转发给非原生渠道')}
                </Form.Select.Option>
              </Form.Select>
            </Col>
          </Row>

          <Text strong style={{ display: 'block', marginTop: 20 }}>
            {t('抓取策略')}
          </Text>
          <Row gutter={16} style={{ marginTop: 8 }}>
            {fetchFields.map(renderField)}
          </Row>

          <Row gutter={16} style={{ marginTop: 20 }}>
            <Col span={24}>
              <Form.TextArea
                field={searchOptionKey('providers')}
                label={t('后端配置（JSON）')}
                style={{ width: '100%' }}
                autosize={{ minRows: 6, maxRows: 16 }}
                onChange={handleFieldChange(searchOptionKey('providers'))}
                extraText={t(
                  '按后端 id 配置：credential_env（全部后端）、endpoint/endpoints/searxng_mode/searxng_language（searxng）、bing_market（bing）、region/safe_search、model/base_url（模型内置引擎与 kimi）、zhipu_engine、metaso_scope、search_type/country/search_language_filter（perplexity）。这里只填环境变量名，不要填密钥。',
                )}
              />
            </Col>
          </Row>

          <Row gutter={16} style={{ marginTop: 16 }}>
            <Col span={24}>
              <Button onClick={() => void onSubmit()}>
                {t('保存搜索设置')}
              </Button>
            </Col>
          </Row>
        </Form.Section>
      </Form>

      <SearchEngineDiagnostics
        options={props.options}
        refresh={props.refresh}
        onServerValueWritten={handleServerValueWritten}
      />
    </Spin>
  );
}
