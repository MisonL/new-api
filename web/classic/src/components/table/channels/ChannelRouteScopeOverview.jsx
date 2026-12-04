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

import React, { useCallback, useEffect, useMemo, useState } from 'react';
import {
  Banner,
  Button,
  Input,
  SideSheet,
  Spin,
  Tag,
  Toast,
  Typography,
} from '@douyinfe/semi-ui';
import {
  IconChevronDown,
  IconChevronUp,
  IconRefresh,
} from '@douyinfe/semi-icons';
import { API } from '../../../helpers';
import { useIsMobile } from '../../../hooks/common/useIsMobile';
import {
  searchRouteScopes,
  summarizeRouteScopes,
} from '../../../helpers/channelRouteScopeSearch';
import ChannelRouteScopeWorkbench from './ChannelRouteScopeWorkbench';

const { Text } = Typography;
const SCOPE_PREVIEW_LIMIT = 200;

// The scope list can hold a thousand entries, so it stays collapsed to a single
// summary row by default; expanding it shows a searchable list instead of a
// flat tag cloud, and one click jumps into the editing workbench.
const ChannelRouteScopeOverview = ({ t }) => {
  const [scopes, setScopes] = useState([]);
  const [loading, setLoading] = useState(false);
  const [expanded, setExpanded] = useState(false);
  const [query, setQuery] = useState('');
  const [routingConfig, setRoutingConfig] = useState(null);
  const [workbenchOpen, setWorkbenchOpen] = useState(false);
  const [workbenchScopeId, setWorkbenchScopeId] = useState('');
  const isMobile = useIsMobile();

  const loadScopes = useCallback(async () => {
    setLoading(true);
    try {
      const response = await API.get('/api/channel-route-scopes');
      const data = response?.data?.data;
      if (!response?.data?.success || !Array.isArray(data)) {
        throw new Error(response?.data?.message || t('路由 Scope 加载失败'));
      }
      setScopes(data);
    } catch (error) {
      Toast.error(error?.message || t('路由 Scope 加载失败'));
    } finally {
      setLoading(false);
    }
  }, [t]);

  const loadRoutingConfig = useCallback(async () => {
    try {
      const response = await API.get('/api/channel-route-scopes/config');
      if (response?.data?.success && response.data.data) {
        setRoutingConfig(response.data.data);
      }
    } catch {
      // The mode tag is informational; the workbench surfaces config errors.
    }
  }, []);

  useEffect(() => {
    void loadScopes();
    void loadRoutingConfig();
  }, [loadScopes, loadRoutingConfig]);

  const summary = useMemo(() => summarizeRouteScopes(scopes), [scopes]);
  const searchResult = useMemo(
    () => searchRouteScopes(scopes, query, SCOPE_PREVIEW_LIMIT),
    [scopes, query],
  );

  const modeTag = useMemo(() => {
    if (!routingConfig) return null;
    if (routingConfig.v2_enabled) {
      return { color: 'green', text: t('V2 生效') };
    }
    if (routingConfig.shadow_enabled) {
      return { color: 'orange', text: t('影子模式') };
    }
    return { color: 'grey', text: t('V2 未启用') };
  }, [routingConfig, t]);

  const openWorkbench = (scopeId = '') => {
    setWorkbenchScopeId(scopeId);
    setWorkbenchOpen(true);
  };

  return (
    <div
      className='rounded-xl border p-3'
      style={{ borderColor: 'var(--semi-color-border)', marginBottom: 12 }}
    >
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <div className='flex items-center gap-2'>
          <Text strong>{t('路由 Scope')}</Text>
          {loading && scopes.length === 0 ? (
            <Spin size='small' />
          ) : (
            <Tag color='blue' size='small'>
              {scopes.length}
            </Tag>
          )}
          {modeTag ? (
            <Tag color={modeTag.color} size='small'>
              {modeTag.text}
            </Tag>
          ) : null}
        </div>
        <div className='flex items-center gap-1'>
          <Button
            size='small'
            theme='borderless'
            onClick={() => openWorkbench()}
          >
            {t('打开工作台')}
          </Button>
          <Button
            size='small'
            theme='borderless'
            icon={expanded ? <IconChevronUp /> : <IconChevronDown />}
            onClick={() => setExpanded((value) => !value)}
          >
            {expanded ? t('收起') : t('展开')}
          </Button>
          <Button
            size='small'
            theme='borderless'
            icon={<IconRefresh />}
            onClick={() => void loadScopes()}
            loading={loading}
          >
            {t('刷新')}
          </Button>
        </div>
      </div>
      {expanded ? (
        <div style={{ marginTop: 8 }}>
          <Input
            value={query}
            onChange={setQuery}
            placeholder={t('搜索分组、模型或渠道')}
            showClear
            aria-label={t('搜索分组、模型或渠道')}
          />
          <div
            className='flex flex-wrap items-center gap-2'
            style={{ marginTop: 8 }}
          >
            <Text type='tertiary' size='small'>
              {t('显示前 {{shown}} 个，共 {{total}} 个', {
                shown: searchResult.matches.length,
                total: searchResult.total,
              })}
            </Text>
            {summary.zeroTrafficCount > 0 ? (
              <Tag color='orange' size='small'>
                {t('{{count}} 个 Scope 权重为 0，不会接收流量', {
                  count: summary.zeroTrafficCount,
                })}
              </Tag>
            ) : null}
            {summary.disabledMemberCount > 0 ? (
              <Tag color='grey' size='small'>
                {t('{{count}} 个成员已停用', {
                  count: summary.disabledMemberCount,
                })}
              </Tag>
            ) : null}
          </div>
          {scopes.length === 0 ? (
            loading ? (
              <Spin size='small' />
            ) : (
              <Banner
                type='info'
                description={t('暂无路由 Scope')}
                style={{ marginTop: 8 }}
              />
            )
          ) : searchResult.matches.length === 0 ? (
            <Banner
              type='info'
              description={t('无匹配的 Scope')}
              style={{ marginTop: 8 }}
            />
          ) : (
            <div
              className='flex flex-col gap-1'
              style={{ marginTop: 8, maxHeight: 320, overflowY: 'auto' }}
            >
              {searchResult.matches.map((scope) => (
                <button
                  key={scope.id}
                  type='button'
                  onClick={() => openWorkbench(scope.id)}
                  className='w-full cursor-pointer rounded-lg border-0 bg-transparent px-2 py-1.5 text-left hover:bg-[var(--semi-color-fill-0)]'
                  style={{ color: 'inherit' }}
                  aria-label={`${scope.group} / ${scope.effective_route_model} / P${scope.route_priority}`}
                >
                  <div className='flex flex-wrap items-center justify-between gap-2'>
                    <Text strong ellipsis={{ showTooltip: true }}>
                      {scope.effective_route_model}
                    </Text>
                    <Text type='tertiary' size='small'>
                      {scope.group} · P{scope.route_priority} ·{' '}
                      {t('{{count}} 个成员', {
                        count: (scope.items || []).length,
                      })}
                    </Text>
                  </div>
                  <div
                    className='text-xs'
                    style={{ color: 'var(--semi-color-text-2)' }}
                  >
                    {(Number(scope.total_weight_bps || 0) / 100).toFixed(2)}%
                  </div>
                </button>
              ))}
            </div>
          )}
          {searchResult.truncated ? (
            <Text
              type='tertiary'
              size='small'
              style={{ display: 'block', marginTop: 8 }}
            >
              {t('显示前 {{shown}} 个，共 {{total}} 个', {
                shown: searchResult.matches.length,
                total: searchResult.total,
              })}
            </Text>
          ) : null}
        </div>
      ) : null}
      <SideSheet
        visible={workbenchOpen}
        onCancel={() => setWorkbenchOpen(false)}
        placement='right'
        width={isMobile ? '100%' : 960}
        title={t('路由 Scope 工作台')}
        bodyStyle={{ padding: 16 }}
      >
        {workbenchOpen ? (
          <ChannelRouteScopeWorkbench
            key={workbenchScopeId || 'all-scopes'}
            t={t}
            initialScopeId={workbenchScopeId}
            routingConfig={routingConfig}
            onConfigChange={setRoutingConfig}
          />
        ) : null}
      </SideSheet>
    </div>
  );
};

export default ChannelRouteScopeOverview;
