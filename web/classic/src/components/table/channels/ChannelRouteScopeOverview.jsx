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

import React, {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import {
  Banner,
  Button,
  Input,
  Modal,
  SideSheet,
  Spin,
  Tag,
  Toast,
  Typography,
} from '@douyinfe/semi-ui';
import {
  IconChevronDown,
  IconChevronUp,
  IconClose,
  IconRefresh,
} from '@douyinfe/semi-icons';
import { API } from '../../../helpers';
import { useIsMobile } from '../../../hooks/common/useIsMobile';
import {
  formatScopeWeightPercent,
  scopeWeightState,
  searchRouteScopes,
  summarizeRouteScopes,
} from '../../../helpers/channelRouteScopeSearch';
import { scopeRequestErrorMessage } from '../../../helpers/channelRouteScopeError';
import ChannelRouteScopeWorkbench from './ChannelRouteScopeWorkbench';

const { Text } = Typography;
const SCOPE_PREVIEW_LIMIT = 200;

const weightTextType = (state) => {
  if (state === 'zero') return 'warning';
  if (state === 'abnormal') return 'danger';
  return 'tertiary';
};

// The scope list can hold a thousand entries, so it stays collapsed to a single
// summary row by default; expanding it shows a searchable list instead of a
// flat tag cloud, and one click jumps into the editing workbench.
const ChannelRouteScopeOverview = ({ t }) => {
  const [scopes, setScopes] = useState([]);
  const [loading, setLoading] = useState(false);
  const [loadError, setLoadError] = useState('');
  const [expanded, setExpanded] = useState(false);
  const [query, setQuery] = useState('');
  const [routingConfig, setRoutingConfig] = useState(null);
  const [configError, setConfigError] = useState(false);
  const [workbenchOpen, setWorkbenchOpen] = useState(false);
  const [workbenchScopeId, setWorkbenchScopeId] = useState('');
  const [workbenchDraftCount, setWorkbenchDraftCount] = useState(0);
  const [stateFilter, setStateFilter] = useState('');
  const scopesRequestRef = useRef(0);
  const isMobile = useIsMobile();

  const loadScopes = useCallback(async () => {
    const requestId = ++scopesRequestRef.current;
    setLoading(true);
    try {
      const response = await API.get('/api/channel-route-scopes', {
        skipErrorHandler: true,
      });
      const data = response?.data?.data;
      if (!response?.data?.success || !Array.isArray(data)) {
        throw new Error(response?.data?.message || t('路由 Scope 加载失败'));
      }
      if (requestId !== scopesRequestRef.current) return;
      setScopes(data);
      setLoadError('');
    } catch (error) {
      if (requestId !== scopesRequestRef.current) return;
      const message = scopeRequestErrorMessage(error, t);
      setLoadError(message);
      Toast.error(message);
    } finally {
      if (requestId === scopesRequestRef.current) setLoading(false);
    }
  }, [t]);

  const loadRoutingConfig = useCallback(async () => {
    try {
      const response = await API.get('/api/channel-route-scopes/config', {
        skipErrorHandler: true,
      });
      if (response?.data?.success && response.data.data) {
        setRoutingConfig(response.data.data);
        setConfigError(false);
      } else {
        setConfigError(true);
      }
    } catch {
      // The workbench surfaces its own config error with a retry; the header
      // still shows that the mode could not be determined.
      setConfigError(true);
    }
  }, []);

  useEffect(() => {
    void loadScopes();
    void loadRoutingConfig();
  }, [loadScopes, loadRoutingConfig]);

  const summary = useMemo(() => summarizeRouteScopes(scopes), [scopes]);
  const searchResult = useMemo(
    () => searchRouteScopes(scopes, query, SCOPE_PREVIEW_LIMIT, stateFilter),
    [scopes, query, stateFilter],
  );

  // Semi's SideSheet has no focus trap of its own and does not move focus on
  // open. Listen on the sheet root (header included) in the capture phase so
  // Tab cycles inside the workbench and Shift+Tab from the close button
  // wraps instead of escaping to the masked page behind.
  useEffect(() => {
    if (!workbenchOpen) return undefined;
    const root = document.querySelector('.semi-sidesheet');
    if (!root) return undefined;
    const collectFocusables = () =>
      [
        ...root.querySelectorAll(
          'button:not([disabled]), [href], input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])',
        ),
      ].filter((el) => el.offsetParent !== null);
    const onKeyDown = (event) => {
      if (event.key !== 'Tab') return;
      const focusables = collectFocusables();
      if (focusables.length === 0) return;
      const first = focusables[0];
      const last = focusables[focusables.length - 1];
      const active = document.activeElement;
      if (!root.contains(active)) {
        event.preventDefault();
        first.focus();
        return;
      }
      if (event.shiftKey && active === first) {
        event.preventDefault();
        last.focus();
      } else if (!event.shiftKey && active === last) {
        event.preventDefault();
        first.focus();
      }
    };
    root.addEventListener('keydown', onKeyDown, true);
    const focusFrame = requestAnimationFrame(() => {
      if (root.contains(document.activeElement)) return;
      const target = collectFocusables()[0] || root;
      target.focus?.();
    });
    return () => {
      cancelAnimationFrame(focusFrame);
      root.removeEventListener('keydown', onKeyDown, true);
    };
  }, [workbenchOpen]);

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

  const handleConfigChange = useCallback((config) => {
    setRoutingConfig(config);
    setConfigError(false);
  }, []);

  const handleScopesChanged = useCallback(() => {
    void loadScopes();
  }, [loadScopes]);

  const openWorkbench = (scopeId = '') => {
    setWorkbenchScopeId(scopeId);
    setWorkbenchDraftCount(0);
    setWorkbenchOpen(true);
  };

  const closeWorkbench = () => {
    if (!workbenchDraftCount) {
      setWorkbenchOpen(false);
      return;
    }
    Modal.confirm({
      title: t('丢弃未保存的修改？'),
      content:
        workbenchDraftCount > 1
          ? t('关闭工作台会丢弃 {{count}} 个 Scope 未保存的权重修改。', {
              count: workbenchDraftCount,
            })
          : t('关闭工作台会丢弃所有未保存的权重修改。'),
      okText: t('丢弃'),
      okType: 'danger',
      cancelText: t('取消'),
      onOk: () => setWorkbenchOpen(false),
    });
  };

  return (
    <div
      className='rounded-xl border p-3'
      style={{ borderColor: 'var(--semi-color-border)', marginBottom: 12 }}
    >
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <div className='flex flex-wrap items-center gap-2'>
          <Text strong>{t('路由 Scope')}</Text>
          <Tag
            color={loadError && scopes.length === 0 ? 'red' : 'blue'}
            size='small'
          >
            {loadError && scopes.length === 0 ? t('加载失败') : scopes.length}
          </Tag>
          {loading ? <Spin size='small' /> : null}
          {modeTag ? (
            <Tag color={modeTag.color} size='small'>
              {modeTag.text}
            </Tag>
          ) : null}
          {configError ? (
            <Button
              size='small'
              theme='borderless'
              type='danger'
              onClick={() => void loadRoutingConfig()}
            >
              {t('配置加载失败，点击重试')}
            </Button>
          ) : null}
          {loadError && scopes.length > 0 ? (
            <Tag color='orange' size='small'>
              {t('数据可能已过期')}
            </Tag>
          ) : null}
          {summary.zeroTrafficCount > 0 ? (
            <button
              type='button'
              className='cursor-pointer border-0 bg-transparent p-0'
              aria-pressed={stateFilter === 'zero'}
              title={t('点击仅显示这些 Scope')}
              style={{
                borderRadius: 4,
                outline:
                  stateFilter === 'zero'
                    ? '2px solid var(--semi-color-primary)'
                    : 'none',
              }}
              onClick={() => {
                setStateFilter((value) => (value === 'zero' ? '' : 'zero'));
                setExpanded(true);
              }}
            >
              <Tag color='orange' size='small'>
                {t('{{count}} 个 Scope 权重为 0，不会接收流量', {
                  count: summary.zeroTrafficCount,
                })}
              </Tag>
            </button>
          ) : null}
          {summary.abnormalWeightCount > 0 ? (
            <button
              type='button'
              className='cursor-pointer border-0 bg-transparent p-0'
              aria-pressed={stateFilter === 'abnormal'}
              title={t('点击仅显示这些 Scope')}
              style={{
                borderRadius: 4,
                outline:
                  stateFilter === 'abnormal'
                    ? '2px solid var(--semi-color-primary)'
                    : 'none',
              }}
              onClick={() => {
                setStateFilter((value) =>
                  value === 'abnormal' ? '' : 'abnormal',
                );
                setExpanded(true);
              }}
            >
              <Tag color='red' size='small'>
                {t('{{count}} 个 Scope 权重合计未归一', {
                  count: summary.abnormalWeightCount,
                })}
              </Tag>
            </button>
          ) : null}
          {summary.disabledMemberCount > 0 ? (
            <Tag color='grey' size='small'>
              {t('{{count}} 个成员已停用', {
                count: summary.disabledMemberCount,
              })}
            </Tag>
          ) : null}
        </div>
        <div className='flex items-center gap-1'>
          <Button
            size='small'
            theme='light'
            type='primary'
            onClick={() => openWorkbench()}
          >
            {t('打开工作台')}
          </Button>
          <Button
            size='small'
            theme='borderless'
            icon={expanded ? <IconChevronUp /> : <IconChevronDown />}
            aria-expanded={expanded}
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
            <Text type='tertiary' size='small' aria-live='polite'>
              {query.trim()
                ? t('命中 {{total}} 个，显示前 {{shown}} 个', {
                    shown: searchResult.matches.length,
                    total: searchResult.total,
                  })
                : t('显示前 {{shown}} 个，共 {{total}} 个', {
                    shown: searchResult.matches.length,
                    total: searchResult.total,
                  })}
            </Text>
            {stateFilter ? (
              <>
                <Tag
                  color={stateFilter === 'abnormal' ? 'red' : 'orange'}
                  size='small'
                >
                  {stateFilter === 'abnormal'
                    ? t('仅看权重未归一')
                    : t('仅看权重为 0')}
                </Tag>
                <Button
                  size='small'
                  theme='borderless'
                  onClick={() => setStateFilter('')}
                >
                  {t('清除筛选')}
                </Button>
              </>
            ) : null}
          </div>
          {scopes.length === 0 ? (
            loading ? (
              <Spin size='small' style={{ marginTop: 8 }} />
            ) : loadError ? (
              <Banner
                type='danger'
                closeIcon={null}
                description={loadError}
                style={{ marginTop: 8 }}
              >
                <Button size='small' onClick={() => void loadScopes()}>
                  {t('重试')}
                </Button>
              </Banner>
            ) : (
              <Banner
                type='info'
                closeIcon={null}
                description={t('暂无路由 Scope')}
                style={{ marginTop: 8 }}
              />
            )
          ) : searchResult.matches.length === 0 ? (
            <Banner
              type='info'
              closeIcon={null}
              description={t('无匹配的 Scope')}
              style={{ marginTop: 8 }}
            />
          ) : (
            <div
              className='flex flex-col gap-1'
              style={{ marginTop: 8, maxHeight: 320, overflowY: 'auto' }}
            >
              {searchResult.matches.map((scope) => {
                const weightState = scopeWeightState(scope.total_weight_bps);
                return (
                  <button
                    key={scope.id}
                    type='button'
                    onClick={() => openWorkbench(scope.id)}
                    className='w-full cursor-pointer rounded-lg border-0 bg-transparent px-2 py-1.5 text-left hover:bg-[var(--semi-color-fill-0)]'
                    style={{ color: 'inherit' }}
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
                    <div className='flex flex-wrap items-center gap-2'>
                      <Text size='small' type={weightTextType(weightState)}>
                        {formatScopeWeightPercent(scope.total_weight_bps)}
                      </Text>
                      {weightState === 'zero' ? (
                        <Tag color='orange' size='small'>
                          {t('权重为 0')}
                        </Tag>
                      ) : null}
                      {weightState === 'abnormal' ? (
                        <Tag color='red' size='small'>
                          {t('权重未归一')}
                        </Tag>
                      ) : null}
                    </div>
                  </button>
                );
              })}
            </div>
          )}
        </div>
      ) : null}
      <SideSheet
        visible={workbenchOpen}
        onCancel={closeWorkbench}
        placement='right'
        width={isMobile ? '100%' : 'min(960px, calc(100vw - 24px))'}
        title={t('路由 Scope 工作台')}
        closeOnEsc
        closeIcon={
          <>
            <IconClose aria-hidden='true' />
            <span className='sr-only'>{t('关闭工作台')}</span>
          </>
        }
        bodyStyle={{ padding: 16 }}
      >
        {workbenchOpen ? (
          <ChannelRouteScopeWorkbench
            key={workbenchScopeId || 'all-scopes'}
            t={t}
            initialScopeId={workbenchScopeId}
            routingConfig={routingConfig}
            onConfigChange={handleConfigChange}
            onDirtyChange={setWorkbenchDraftCount}
            onScopesChanged={handleScopesChanged}
          />
        ) : null}
      </SideSheet>
    </div>
  );
};

export default ChannelRouteScopeOverview;
