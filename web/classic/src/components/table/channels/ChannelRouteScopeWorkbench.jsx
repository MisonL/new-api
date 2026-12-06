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
  useReducer,
  useRef,
  useState,
} from 'react';
import {
  Banner,
  Button,
  Input,
  InputNumber,
  Modal,
  Select,
  Space,
  Spin,
  Switch,
  Table,
  Tag,
  Toast,
  Typography,
} from '@douyinfe/semi-ui';
import { IconRefresh, IconSave } from '@douyinfe/semi-icons';
import { API } from '../../../helpers';
import { useIsMobile } from '../../../hooks/common/useIsMobile';
import {
  formatScopeWeightPercent,
  scopeWeightState,
  searchRouteScopes,
  summarizeRouteScopes,
} from '../../../helpers/channelRouteScopeSearch';
import { scopeRequestErrorMessage } from '../../../helpers/channelRouteScopeError';
import {
  adjustRouteWeightsWithReason,
  equalizeRouteWeights,
  formatRouteWeightPercent,
  parseRouteWeightPercent,
  ROUTE_WEIGHT_TOTAL_BPS,
  routeDraftMatchesServer,
} from '../../../helpers/channelRouteWeight';

const { Text } = Typography;
const SCOPE_LIST_LIMIT = 200;

const isVersionConflict = (error) => error?.response?.status === 409;

const sourceLabel = (snapshot, t) => {
  if (!snapshot.confirmed) return t('未确认');
  if (snapshot.source === 'redis') return t('Redis 实时');
  if (snapshot.source === 'local_fallback') return t('本地兜底');
  return snapshot.source;
};

const serverWeightInputs = (scope) =>
  Object.fromEntries(
    (scope?.items || []).map((item) => [
      item.channel_id,
      formatRouteWeightPercent(item.route_weight_bps),
    ]),
  );

const serverPriority = (scope) => scope?.route_priority || 0;

const draftMatchesServer = (scope, weights, priorityValue) => {
  if (!scope) return true;
  return routeDraftMatchesServer(
    scope.items,
    weights,
    priorityValue,
    serverPriority(scope),
  );
};

// The workbench is rendered inside a side sheet from the channel page. It keeps
// the editing semantics (percent inputs over bps storage, equal/proportional
// redistribution, per-row locks and version-checked saves) and adds a
// searchable scope list so a deployment with hundreds of pools stays usable.
const ChannelRouteScopeWorkbench = ({
  t,
  initialScopeId = '',
  routingConfig = null,
  onConfigChange = null,
  onDirtyChange = null,
  onScopesChanged = null,
}) => {
  const [scopes, setScopes] = useState([]);
  const [selectedId, setSelectedId] = useState('');
  const [query, setQuery] = useState('');
  const [stateFilter, setStateFilter] = useState('');
  const [weightInputs, setWeightInputs] = useState({});
  const [priority, setPriority] = useState(0);
  const [locked, setLocked] = useState({});
  const [redistributionMode, setRedistributionMode] = useState('equal_adjust');
  const [metrics, setMetrics] = useState(null);
  const [metricsError, setMetricsError] = useState(false);
  const [config, setConfig] = useState(routingConfig);
  const [configLoaded, setConfigLoaded] = useState(Boolean(routingConfig));
  const [configError, setConfigError] = useState('');
  const [loadError, setLoadError] = useState('');
  const [conflictNotice, setConflictNotice] = useState('');
  const [loading, setLoading] = useState(false);
  const [saving, setSaving] = useState(false);
  const scopesRequestRef = useRef(0);
  const initialAppliedRef = useRef('');
  const draftsRef = useRef(new Map());
  const lastScopeRef = useRef(null);
  const forceCleanOutgoingRef = useRef('');
  const renamedFromIdRef = useRef('');
  const selectedRowRef = useRef(null);
  const editorRef = useRef(null);
  const currentDraftRef = useRef(null);
  const [draftsVersion, bumpDraftsVersion] = useReducer(
    (version) => version + 1,
    0,
  );
  const isMobile = useIsMobile();

  const selectedScope = useMemo(
    () => scopes.find((scope) => scope.id === selectedId) || null,
    [scopes, selectedId],
  );
  const draftDirty = useMemo(() => {
    if (!selectedScope) return false;
    return !draftMatchesServer(selectedScope, weightInputs, priority);
  }, [selectedScope, weightInputs, priority]);
  currentDraftRef.current = selectedScope
    ? { scopeId: selectedScope.id, weights: weightInputs, priority }
    : null;
  // Scope editing is available whenever any request may route through
  // scopes, even if the configured default mode stays traditional.
  const v2Enabled =
    config?.scope_mode_active === true || config?.v2_enabled === true;

  useEffect(() => {
    if (!routingConfig) return;
    setConfig(routingConfig);
    setConfigError('');
    setConfigLoaded(true);
  }, [routingConfig]);

  const loadRoutingConfig = useCallback(async () => {
    if (routingConfig) return;
    try {
      const response = await API.get('/api/channel-route-scopes/config', {
        skipErrorHandler: true,
      });
      if (!response?.data?.success || !response.data.data) {
        throw new Error(response?.data?.message || t('路由 Scope 加载失败'));
      }
      setConfig(response.data.data);
      setConfigError('');
      onConfigChange?.(response.data.data);
    } catch (error) {
      // Never guess a disabled config here: an unreachable config endpoint is
      // an unknown editability state, not "V2 is off".
      setConfigError(
        scopeRequestErrorMessage(
          error,
          t,
          '路由配置加载失败，无法确认可编辑性',
        ),
      );
    } finally {
      setConfigLoaded(true);
    }
  }, [routingConfig, onConfigChange, t]);

  const loadScopes = useCallback(
    async (options = {}) => {
      const requestId = ++scopesRequestRef.current;
      setLoading(true);
      try {
        const response = await API.get('/api/channel-route-scopes', {
          skipErrorHandler: true,
          disableDuplicate: Boolean(options?.disableDuplicate),
        });
        if (!response?.data?.success || !Array.isArray(response.data.data)) {
          throw new Error(response?.data?.message || t('路由 Scope 加载失败'));
        }
        const nextScopes = response.data.data;
        if (requestId !== scopesRequestRef.current) return;
        // Drafts keyed by a scope id that no longer exists can never be
        // restored (the scope id embeds the priority, so a concurrent move
        // retires it). Drop them and say so instead of keeping an invisible
        // draft that only shows up in discard confirmations.
        const nextScopeIds = new Set(nextScopes.map((scope) => scope.id));
        const prunedDraftIds = [];
        for (const draftScopeId of [...draftsRef.current.keys()]) {
          if (!nextScopeIds.has(draftScopeId)) {
            draftsRef.current.delete(draftScopeId);
            prunedDraftIds.push(draftScopeId);
          }
        }
        // The scope being edited also loses its id when another admin moves
        // it. Its draft lives in component state, not in the map yet, so this
        // has to be handled independently of the map contents; otherwise the
        // draft effect would persist it under the retired id right after.
        const currentScope = lastScopeRef.current;
        const currentDraft = currentDraftRef.current;
        // A rename we initiated retires the old id on purpose; that is not a
        // scope that vanished under us.
        const renamedFrom = renamedFromIdRef.current;
        renamedFromIdRef.current = '';
        const currentScopeVanished = Boolean(
          currentScope &&
          currentScope.id !== renamedFrom &&
          !nextScopeIds.has(currentScope.id),
        );
        const currentDraftDiscarded =
          currentScopeVanished &&
          currentDraft?.scopeId === currentScope.id &&
          !draftMatchesServer(
            currentScope,
            currentDraft.weights,
            currentDraft.priority,
          );
        if (currentScopeVanished) {
          forceCleanOutgoingRef.current = currentScope.id;
        }
        if (prunedDraftIds.length > 0 || currentScopeVanished) {
          bumpDraftsVersion();
          setConflictNotice('');
          if (prunedDraftIds.length > 0 || currentDraftDiscarded) {
            Toast.warning(t('该 Scope 已不存在，未保存的草稿已丢弃'));
          }
        }
        setScopes(nextScopes);
        setLoadError('');
        setSelectedId((current) =>
          nextScopes.some((scope) => scope.id === current)
            ? current
            : nextScopes[0]?.id || '',
        );
      } catch (error) {
        if (requestId !== scopesRequestRef.current) return;
        const message = scopeRequestErrorMessage(error, t);
        setLoadError(message);
        Toast.error(message);
      } finally {
        if (requestId === scopesRequestRef.current) setLoading(false);
      }
    },
    [t],
  );

  useEffect(() => {
    void loadRoutingConfig();
    void loadScopes();
  }, [loadRoutingConfig, loadScopes]);

  useEffect(() => {
    if (!initialScopeId || initialAppliedRef.current === initialScopeId) {
      return;
    }
    if (scopes.some((scope) => scope.id === initialScopeId)) {
      initialAppliedRef.current = initialScopeId;
      setSelectedId(initialScopeId);
    }
  }, [initialScopeId, scopes]);

  useEffect(() => {
    const previousScope = lastScopeRef.current;
    let draftsChanged = false;
    // Persist the outgoing draft before the incoming scope resets the inputs,
    // so clicking a row (or a reload) never silently drops unsaved edits.
    if (previousScope) {
      const forceCleanId = forceCleanOutgoingRef.current;
      forceCleanOutgoingRef.current = '';
      if (forceCleanId === previousScope.id) {
        draftsChanged = draftsRef.current.delete(previousScope.id);
      } else if (!draftMatchesServer(previousScope, weightInputs, priority)) {
        if (!draftsRef.current.has(previousScope.id)) draftsChanged = true;
        draftsRef.current.set(previousScope.id, {
          weights: weightInputs,
          priority,
        });
      } else {
        draftsChanged = draftsRef.current.delete(previousScope.id);
      }
    }
    lastScopeRef.current = selectedScope;
    if (!selectedScope) {
      if (draftsChanged) bumpDraftsVersion();
      setWeightInputs({});
      setPriority(0);
      setMetrics(null);
      setMetricsError(false);
      return;
    }
    const savedDraft = draftsRef.current.get(selectedScope.id);
    if (
      savedDraft &&
      draftMatchesServer(selectedScope, savedDraft.weights, savedDraft.priority)
    ) {
      if (draftsRef.current.delete(selectedScope.id)) draftsChanged = true;
    }
    if (draftsChanged) bumpDraftsVersion();
    const effectiveDraft = draftsRef.current.get(selectedScope.id);
    setWeightInputs(
      effectiveDraft
        ? effectiveDraft.weights
        : serverWeightInputs(selectedScope),
    );
    setPriority(
      effectiveDraft ? effectiveDraft.priority : serverPriority(selectedScope),
    );
    setLocked({});
    setMetrics(null);
    setMetricsError(false);
    let active = true;
    API.get(`/api/channel-route-scopes/${selectedScope.id}/metrics`, {
      skipErrorHandler: true,
    })
      .then((response) => {
        if (!active) return;
        if (response?.data?.success) {
          setMetrics(response.data.data || null);
          setMetricsError(false);
        } else {
          setMetricsError(true);
        }
      })
      .catch(() => {
        if (active) setMetricsError(true);
      });
    return () => {
      active = false;
    };
  }, [selectedScope]);

  useEffect(() => {
    if (!selectedScope?.id) return;
    selectedRowRef.current?.scrollIntoView({ block: 'nearest' });
  }, [selectedScope?.id]);

  useEffect(() => {
    // Report how many scopes hold unsaved work so the host can name the loss
    // in its discard confirmation instead of a bare "some changes".
    const selectedDraftPending =
      draftDirty && selectedScope && !draftsRef.current.has(selectedScope.id);
    onDirtyChange?.(draftsRef.current.size + (selectedDraftPending ? 1 : 0));
  }, [draftDirty, selectedScope?.id, draftsVersion, onDirtyChange]);

  useEffect(
    () => () => {
      onDirtyChange?.(0);
    },
    [onDirtyChange],
  );

  useEffect(() => {
    // Drafts live in memory only; a browser refresh would lose them without
    // the confirm the in-app close paths already provide.
    if (!draftDirty && draftsRef.current.size === 0) return undefined;
    const warnBeforeUnload = (event) => {
      event.preventDefault();
      event.returnValue = '';
    };
    window.addEventListener('beforeunload', warnBeforeUnload);
    return () => window.removeEventListener('beforeunload', warnBeforeUnload);
  }, [draftDirty, draftsVersion]);

  const searchResult = useMemo(
    () => searchRouteScopes(scopes, query, SCOPE_LIST_LIMIT, stateFilter),
    [scopes, query, stateFilter],
  );
  const summary = useMemo(() => summarizeRouteScopes(scopes), [scopes]);

  const metricsByChannel = useMemo(
    () =>
      new Map((metrics?.items || []).map((item) => [item.channel_id, item])),
    [metrics],
  );

  const changeWeight = (channelId, value) => {
    const raw = value === null || value === undefined ? '' : String(value);
    const target = parseRouteWeightPercent(raw);
    if (target === null) {
      setWeightInputs((current) => ({ ...current, [channelId]: raw }));
      return;
    }
    const items = selectedScope?.items || [];
    const targetIndex = items.findIndex(
      (item) => item.channel_id === channelId,
    );
    if (targetIndex < 0) return;
    if (locked[channelId]) {
      Toast.error(t('调整前请先解锁该渠道'));
      return;
    }
    const currentValues = items.map(
      (item) =>
        parseRouteWeightPercent(weightInputs[item.channel_id] || '') ?? 0,
    );
    if (
      currentValues.reduce((sum, current) => sum + current, 0) !==
      ROUTE_WEIGHT_TOTAL_BPS
    ) {
      // A draft whose total is not 100% (for example a stored 200% pool) takes
      // plain typing instead of a linked adjustment; the banner and the save
      // guard keep the total honest without rejecting every keystroke.
      setWeightInputs((current) => ({ ...current, [channelId]: raw }));
      return;
    }
    const outcome = adjustRouteWeightsWithReason(
      currentValues,
      targetIndex,
      target,
      redistributionMode,
      items.map((item) => Boolean(locked[item.channel_id])),
    );
    if (!outcome.ok) {
      // One message per failure cause: blaming locks when the pool has a
      // single channel, or when unlocked siblings simply cannot spare the
      // weight, sends operators to flip switches that do not apply.
      const reasonMessages = {
        single_channel: t('该 Scope 只有 1 个渠道，权重只能为 100%'),
        locked_others: t('请先解锁其他渠道再调整该权重'),
        insufficient_capacity: t('其他渠道可让出的权重不足，请先调整其他渠道'),
        invalid: t('权重输入无效，请检查后重试'),
      };
      Toast.error(reasonMessages[outcome.reason] || reasonMessages.invalid);
      return;
    }
    const next = outcome.result;
    setWeightInputs(
      Object.fromEntries(
        items.map((item, index) => [
          item.channel_id,
          formatRouteWeightPercent(next[index]),
        ]),
      ),
    );
  };

  const weightTotal = (selectedScope?.items || []).reduce((total, item) => {
    const value = parseRouteWeightPercent(weightInputs[item.channel_id] || '');
    return value === null ? Number.NaN : total + value;
  }, 0);

  const equalizeDraft = () => {
    if (!selectedScope) return;
    const items = selectedScope.items;
    const currentValues = items.map(
      (item) =>
        parseRouteWeightPercent(weightInputs[item.channel_id] || '') ?? 0,
    );
    const next = equalizeRouteWeights(
      currentValues,
      items.map((item) => Boolean(locked[item.channel_id])),
    );
    if (!next) {
      Toast.error(t('锁定渠道的权重合计已超过 100%，请先解锁或调整锁定行'));
      return;
    }
    setWeightInputs(
      Object.fromEntries(
        items.map((item, index) => [
          item.channel_id,
          formatRouteWeightPercent(next[index]),
        ]),
      ),
    );
  };
  const allWeightsZero =
    Boolean(selectedScope?.items?.length) &&
    selectedScope.items.every(
      (item) =>
        parseRouteWeightPercent(weightInputs[item.channel_id] || '') === 0,
    );

  const reportSaveError = (error) => {
    if (isVersionConflict(error)) {
      setConflictNotice(
        t('路由配置已被其他改动更新，未保存的草稿已保留，请核对后重新保存'),
      );
      return;
    }
    Toast.error(scopeRequestErrorMessage(error, t, '路由 Scope 保存失败'));
  };

  const saveWeights = async () => {
    if (!selectedScope) return;
    if (!v2Enabled) {
      Toast.error(t('V2 路由未启用，Scope 只能查看'));
      return;
    }
    if (
      (selectedScope.items || []).some(
        (item) =>
          parseRouteWeightPercent(weightInputs[item.channel_id] || '') === null,
      ) ||
      weightTotal !== ROUTE_WEIGHT_TOTAL_BPS
    ) {
      Toast.error(t('路由权重总和必须为 100%'));
      return;
    }
    setSaving(true);
    try {
      const response = await API.put(
        `/api/channel-route-scopes/${selectedScope.id}/weights`,
        {
          version: selectedScope.version,
          mode: redistributionMode,
          items: selectedScope.items.map((item) => ({
            channel_id: item.channel_id,
            route_weight_bps: parseRouteWeightPercent(
              weightInputs[item.channel_id] || '',
            ),
          })),
        },
        { skipErrorHandler: true },
      );
      if (!response?.data?.success) {
        throw new Error(response?.data?.message || t('路由 Scope 保存失败'));
      }
      setConflictNotice('');
      Toast.success(t('路由权重已保存'));
      await loadScopes({ disableDuplicate: true });
      onScopesChanged?.();
    } catch (error) {
      reportSaveError(error);
      await loadScopes({ disableDuplicate: true });
    } finally {
      setSaving(false);
    }
  };

  const savePriority = async () => {
    if (!selectedScope) return;
    if (!v2Enabled) {
      Toast.error(t('V2 路由未启用，Scope 只能查看'));
      return;
    }
    if (
      priority === '' ||
      priority === null ||
      priority === undefined ||
      !Number.isInteger(Number(priority)) ||
      Number(priority) < 0
    ) {
      Toast.error(t('路由优先级必须是非负整数'));
      return;
    }
    const targetPriority = Number(priority);
    let mergeOccupied = null;
    if (targetPriority !== serverPriority(selectedScope)) {
      mergeOccupied =
        scopes.find(
          (scope) =>
            scope.id !== selectedScope.id &&
            scope.group === selectedScope.group &&
            scope.effective_route_model ===
              selectedScope.effective_route_model &&
            scope.route_priority === targetPriority,
        ) || null;
      if (mergeOccupied) {
        const mergePrompt = t(
          '目标优先级 P{{priority}} 已存在（{{count}} 个成员）。保存后两个 Scope 的成员将合并，并按现有权重比例重新归一化到 100%。',
          {
            priority: mergeOccupied.route_priority,
            count: (mergeOccupied.items || []).length,
          },
        );
        // Merging replaces the weight inputs with the server's renormalized
        // snapshot; say so before the operator confirms instead of silently
        // dropping the unsaved edits afterwards.
        const content = draftDirty ? (
          <>
            {mergePrompt}
            <br />
            {t('当前未保存的权重草稿将被丢弃。')}
          </>
        ) : (
          mergePrompt
        );
        const confirmed = await new Promise((resolve) => {
          Modal.confirm({
            title: t('合并到已有优先级？'),
            content,
            okText: t('合并并保存'),
            // The merge itself is intended, but it also drops the draft.
            okType: draftDirty ? 'danger' : 'primary',
            cancelText: t('取消'),
            onOk: () => resolve(true),
            onCancel: () => resolve(false),
          });
        });
        if (!confirmed) return;
      }
    }
    setSaving(true);
    try {
      const response = await API.put(
        `/api/channel-route-scopes/${selectedScope.id}/priority`,
        { version: selectedScope.version, route_priority: targetPriority },
        { skipErrorHandler: true },
      );
      if (!response?.data?.success) {
        throw new Error(response?.data?.message || t('路由 Scope 保存失败'));
      }
      // The scope id embeds the priority, so a move retires the old id.
      // Detect from the server response whether a merge actually happened:
      // another admin may have moved a scope into the target priority after
      // our client snapshot, or removed it before the PUT. A merge keeps no
      // draft (the merged server state is authoritative); a plain move
      // carries any unsaved weight draft onto the new id.
      const previousScopeId = selectedScope.id;
      const nextScopeId = response?.data?.data?.scope?.id;
      const resultItems = response?.data?.data?.scope?.items || [];
      const sourceChannelIds = new Set(
        (selectedScope.items || []).map((item) => item.channel_id),
      );
      // A merge adds members, so any channel absent from the source proves
      // one happened. Do not derive this from the possibly stale target
      // snapshot: another admin may have replaced the target's members
      // between our load and the PUT while the source version still matched.
      const resultGrew = resultItems.some(
        (item) => !sourceChannelIds.has(item.channel_id),
      );
      const unexpectedMerge = !mergeOccupied && resultGrew;
      if (unexpectedMerge) {
        Toast.warning(
          t('目标优先级已被占用，本次保存按合并处理，请核对成员与权重'),
        );
      }
      if (nextScopeId && nextScopeId !== previousScopeId) {
        draftsRef.current.delete(previousScopeId);
        if (resultGrew) {
          draftsRef.current.delete(nextScopeId);
        } else if (draftDirty) {
          draftsRef.current.set(nextScopeId, {
            weights: weightInputs,
            priority: targetPriority,
          });
        }
        bumpDraftsVersion();
        forceCleanOutgoingRef.current = previousScopeId;
        renamedFromIdRef.current = previousScopeId;
      }
      if (nextScopeId) {
        // Never steal a selection the operator made while the PUT was in
        // flight.
        setSelectedId((current) =>
          current === previousScopeId ? nextScopeId : current,
        );
      }
      setConflictNotice('');
      Toast.success(t('路由优先级已保存'));
      await loadScopes({ disableDuplicate: true });
      onScopesChanged?.();
    } catch (error) {
      reportSaveError(error);
      await loadScopes({ disableDuplicate: true });
    } finally {
      setSaving(false);
    }
  };

  const discardDraftsAndReload = () => {
    draftsRef.current.clear();
    bumpDraftsVersion();
    setConflictNotice('');
    if (selectedScope) {
      setWeightInputs(serverWeightInputs(selectedScope));
      setPriority(serverPriority(selectedScope));
    }
    setLocked({});
    void loadScopes({ disableDuplicate: true });
  };

  const handleRefresh = () => {
    if (!draftDirty && draftsRef.current.size === 0) {
      void loadScopes();
      return;
    }
    const selectedPending =
      draftDirty && selectedScope && !draftsRef.current.has(selectedScope.id);
    const draftCount = draftsRef.current.size + (selectedPending ? 1 : 0);
    Modal.confirm({
      title: t('丢弃未保存的修改？'),
      content:
        draftCount > 1
          ? t('刷新会丢弃 {{count}} 个 Scope 未保存的权重草稿，是否继续？', {
              count: draftCount,
            })
          : t('刷新会丢弃所有未保存的权重草稿，是否继续？'),
      okText: t('丢弃'),
      okType: 'danger',
      cancelText: t('取消'),
      onOk: discardDraftsAndReload,
    });
  };

  const resetDraft = () => {
    if (!selectedScope) return;
    if (draftsRef.current.delete(selectedScope.id)) bumpDraftsVersion();
    setWeightInputs(serverWeightInputs(selectedScope));
    setPriority(serverPriority(selectedScope));
    setLocked({});
    setConflictNotice('');
  };

  const columns = [
    {
      title: t('渠道'),
      dataIndex: 'channel_name',
      render: (_value, item) => (
        <div>
          <Text
            strong
            ellipsis={{ showTooltip: true }}
            style={{ maxWidth: 220, display: 'block' }}
          >
            {`#${item.channel_id} ${item.channel_name}`}
          </Text>
          <div style={{ fontSize: 12, color: 'var(--semi-color-text-2)' }}>
            {item.ability_enabled ? t('能力已启用') : t('能力未启用')}
          </div>
        </div>
      ),
    },
    {
      title: t('权重 (%)'),
      dataIndex: 'route_weight_bps',
      render: (_value, item) => (
        <Input
          min={0}
          max={100}
          step='0.01'
          type='number'
          value={weightInputs[item.channel_id] ?? ''}
          onChange={(value) => changeWeight(item.channel_id, value)}
          disabled={saving || !v2Enabled || Boolean(locked[item.channel_id])}
          style={{ width: 120, ...(isMobile ? { minHeight: 44 } : {}) }}
          aria-label={t('Route weight for {{channel}}', {
            channel: item.channel_name,
          })}
        />
      ),
    },
    {
      title: t('最大并发'),
      dataIndex: 'max_concurrency',
      render: (value) => value || t('不限'),
    },
    {
      title: t('容量'),
      render: (_value, item) => {
        const snapshot = metricsByChannel.get(item.channel_id);
        if (!snapshot || item.max_concurrency <= 0) return '-';
        return `${snapshot.current_in_flight}/${item.max_concurrency} (${sourceLabel(snapshot, t)})`;
      },
    },
    {
      title: t('锁定'),
      render: (_value, item) => (
        <Switch
          checked={Boolean(locked[item.channel_id])}
          onChange={(checked) =>
            setLocked((current) => ({ ...current, [item.channel_id]: checked }))
          }
          disabled={saving || !v2Enabled}
          aria-label={t('锁定 {{channel}} 权重', {
            channel: item.channel_name,
          })}
        />
      ),
    },
    {
      title: t('状态'),
      dataIndex: 'channel_status',
      render: (value) => (
        <Tag color={value === 1 ? 'green' : 'grey'}>
          {value === 1 ? t('启用') : t('停用')}
        </Tag>
      ),
    },
  ];

  return (
    <div>
      {!configLoaded ? (
        <Spin size='small' />
      ) : (
        <>
          {configError ? (
            <Banner
              type='danger'
              closeIcon={null}
              description={t('路由配置加载失败，无法确认可编辑性')}
              style={{ marginBottom: 12 }}
            >
              <Button size='small' onClick={() => void loadRoutingConfig()}>
                {t('重试')}
              </Button>
            </Banner>
          ) : !v2Enabled ? (
            <Banner
              type='warning'
              closeIcon={null}
              description={
                config?.shadow_enabled
                  ? t('路由影子模式已启用，当前流量仍由旧选择器处理')
                  : t('V2 路由未启用，Scope 编辑为只读')
              }
              style={{ marginBottom: 12 }}
            />
          ) : config?.routing_mode === 'traditional' ? (
            <Banner
              type='info'
              closeIcon={null}
              description={t(
                '默认走传统路由；Scope 仅对覆盖为 Scope 模式的分组/用户生效',
              )}
              style={{ marginBottom: 12 }}
            />
          ) : null}
          <div
            className='flex flex-wrap items-start gap-3'
            style={{ marginBottom: 12 }}
          >
            <div
              style={{
                width: isMobile ? '100%' : 300,
                flexShrink: 0,
              }}
            >
              <Input
                value={query}
                onChange={setQuery}
                placeholder={t('搜索 Scope（分组 / 模型 / 渠道）')}
                showClear
                aria-label={t('搜索 Scope（分组 / 模型 / 渠道）')}
              />
              <div
                className='flex flex-wrap items-center gap-2'
                style={{ marginTop: 8 }}
              >
                <Text type='tertiary' size='small' aria-live='polite'>
                  {t('显示前 {{shown}} 个，共 {{total}} 个', {
                    shown: searchResult.matches.length,
                    total: searchResult.total,
                  })}
                </Text>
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
                    onClick={() =>
                      setStateFilter((value) =>
                        value === 'zero' ? '' : 'zero',
                      )
                    }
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
                    onClick={() =>
                      setStateFilter((value) =>
                        value === 'abnormal' ? '' : 'abnormal',
                      )
                    }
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
              <div
                className='flex flex-col gap-1'
                style={{
                  marginTop: 8,
                  maxHeight: isMobile ? 200 : 480,
                  overflowY: 'auto',
                }}
              >
                {scopes.length === 0 ? (
                  loading ? (
                    <Spin size='small' />
                  ) : loadError ? (
                    <Banner
                      type='danger'
                      closeIcon={null}
                      description={loadError}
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
                    />
                  )
                ) : searchResult.matches.length === 0 ? (
                  <Banner
                    type='info'
                    closeIcon={null}
                    description={t('无匹配的 Scope')}
                  />
                ) : (
                  searchResult.matches.map((scope) => {
                    const selected = scope.id === selectedScope?.id;
                    const weightState = scopeWeightState(
                      scope.total_weight_bps,
                    );
                    const hasDraft =
                      draftsRef.current.has(scope.id) ||
                      (selected && draftDirty);
                    return (
                      <button
                        key={scope.id}
                        type='button'
                        ref={selected ? selectedRowRef : undefined}
                        onClick={() => {
                          setConflictNotice('');
                          setSelectedId(scope.id);
                          if (isMobile) {
                            // On phones the list sits above the editor; bring
                            // the editing column into view after selection.
                            requestAnimationFrame(() => {
                              const reduceMotion = window.matchMedia?.(
                                '(prefers-reduced-motion: reduce)',
                              )?.matches;
                              editorRef.current?.scrollIntoView({
                                block: 'start',
                                behavior: reduceMotion ? 'auto' : 'smooth',
                              });
                            });
                          }
                        }}
                        className={`w-full cursor-pointer rounded-lg border-0 px-2 py-1.5 text-left ${
                          selected
                            ? 'bg-[var(--semi-color-primary-light-default)]'
                            : 'bg-transparent hover:bg-[var(--semi-color-fill-0)]'
                        }`}
                        style={{
                          color: 'inherit',
                          borderLeft: selected
                            ? '2px solid var(--semi-color-primary)'
                            : '2px solid transparent',
                        }}
                        aria-current={selected ? 'true' : undefined}
                      >
                        <div className='flex items-center justify-between gap-2'>
                          <Text strong ellipsis={{ showTooltip: true }}>
                            {scope.effective_route_model}
                          </Text>
                          <Text type='tertiary' size='small'>
                            P{scope.route_priority}
                          </Text>
                        </div>
                        <div className='flex flex-wrap items-center gap-2'>
                          <Text
                            size='small'
                            type='tertiary'
                            style={{ fontVariantNumeric: 'tabular-nums' }}
                          >
                            {scope.group} ·{' '}
                            {t('{{count}} 个成员', {
                              count: (scope.items || []).length,
                            })}{' '}
                            ·{' '}
                          </Text>
                          <Text
                            size='small'
                            type={
                              weightState === 'abnormal'
                                ? 'danger'
                                : weightState === 'zero'
                                  ? 'warning'
                                  : 'tertiary'
                            }
                            style={{ fontVariantNumeric: 'tabular-nums' }}
                          >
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
                          {hasDraft ? (
                            <Tag color='orange' size='small'>
                              {t('有草稿')}
                            </Tag>
                          ) : null}
                        </div>
                      </button>
                    );
                  })
                )}
              </div>
            </div>
            <div ref={editorRef} style={{ flex: '1 1 420px', minWidth: 0 }}>
              <Space wrap style={{ marginBottom: 12 }}>
                <Button
                  theme='borderless'
                  icon={<IconRefresh />}
                  onClick={handleRefresh}
                  loading={loading}
                  disabled={saving}
                  style={isMobile ? { minHeight: 44 } : undefined}
                >
                  {t('刷新')}
                </Button>
                {config ? (
                  <Tag
                    color={
                      config.routing_mode === 'scope'
                        ? 'green'
                        : config.shadow_enabled
                          ? 'orange'
                          : 'grey'
                    }
                    size='small'
                  >
                    {config.routing_mode === 'scope'
                      ? t('Scope 模式')
                      : t('传统模式')}
                  </Tag>
                ) : null}
                {selectedScope ? (
                  <>
                    <Text
                      strong
                      ellipsis={{ showTooltip: true }}
                      style={{ maxWidth: 340 }}
                    >
                      {`${selectedScope.group} · ${selectedScope.effective_route_model} · P${selectedScope.route_priority}`}
                    </Text>
                    <Text type='tertiary' size='small'>
                      {t('版本')}{' '}
                      <Text
                        code
                        size='small'
                        style={{
                          backgroundColor: 'var(--semi-color-fill-1)',
                          fontVariantNumeric: 'tabular-nums',
                        }}
                      >
                        {selectedScope.version
                          ? String(selectedScope.version).slice(0, 12)
                          : '-'}
                      </Text>
                    </Text>
                  </>
                ) : null}
              </Space>
              {selectedScope ? (
                <>
                  <Space wrap style={{ marginBottom: 12 }}>
                    <InputNumber
                      value={priority}
                      min={0}
                      precision={0}
                      prefix={
                        <span style={{ paddingRight: 6, whiteSpace: 'nowrap' }}>
                          {t('优先级')}
                        </span>
                      }
                      onChange={setPriority}
                      disabled={saving || !v2Enabled}
                      aria-label={t('路由优先级')}
                      style={isMobile ? { minHeight: 44 } : undefined}
                    />
                    <Button
                      icon={<IconSave />}
                      theme='light'
                      onClick={() => void savePriority()}
                      loading={saving}
                      disabled={saving || !v2Enabled || priority === ''}
                      style={isMobile ? { minHeight: 44 } : undefined}
                    >
                      {t('保存优先级')}
                    </Button>
                    <Select
                      value={redistributionMode}
                      onChange={setRedistributionMode}
                      optionList={[
                        { value: 'equal_adjust', label: t('平均调整') },
                        {
                          value: 'proportional_adjust',
                          label: t('按比例调整'),
                        },
                      ]}
                      disabled={
                        saving || !v2Enabled || selectedScope.items.length <= 1
                      }
                      style={{
                        width: 160,
                        ...(isMobile ? { minHeight: 44 } : {}),
                      }}
                      aria-label={t('权重再分配方式')}
                    />
                    <Button
                      onClick={equalizeDraft}
                      disabled={
                        saving ||
                        !v2Enabled ||
                        selectedScope.items.every((item) =>
                          Boolean(locked[item.channel_id]),
                        )
                      }
                      style={isMobile ? { minHeight: 44 } : undefined}
                    >
                      {t('均分')}
                    </Button>
                    <Text
                      type={
                        weightTotal === ROUTE_WEIGHT_TOTAL_BPS
                          ? 'tertiary'
                          : 'danger'
                      }
                      style={{ fontVariantNumeric: 'tabular-nums' }}
                    >
                      {t('权重总和显示', {
                        current: Number.isFinite(weightTotal)
                          ? (weightTotal / 100).toFixed(2)
                          : '--',
                        total: '100.00',
                      })}
                    </Text>
                  </Space>
                  {conflictNotice ? (
                    <Banner
                      type='danger'
                      closeIcon={null}
                      description={conflictNotice}
                      style={{ marginBottom: 12 }}
                    />
                  ) : null}
                  {allWeightsZero ? (
                    <Banner
                      type='warning'
                      closeIcon={null}
                      description={t(
                        '所有路由权重都是 0%，该 Scope 不会接收流量',
                      )}
                      style={{ marginBottom: 12 }}
                    />
                  ) : null}
                  {Number.isFinite(weightTotal) &&
                  weightTotal !== ROUTE_WEIGHT_TOTAL_BPS ? (
                    <Banner
                      type='warning'
                      closeIcon={null}
                      description={t('权重合计不是 100%，请先均分再调整')}
                      style={{ marginBottom: 12 }}
                    />
                  ) : null}
                  <Space wrap style={{ marginBottom: 12 }}>
                    <Button
                      theme='light'
                      onClick={resetDraft}
                      disabled={saving || !v2Enabled || !draftDirty}
                      style={isMobile ? { minHeight: 44 } : undefined}
                    >
                      {t('重置草稿')}
                    </Button>
                    <Button
                      icon={<IconSave />}
                      theme='solid'
                      type='primary'
                      onClick={() => void saveWeights()}
                      loading={saving}
                      disabled={saving || !v2Enabled}
                      style={isMobile ? { minHeight: 44 } : undefined}
                    >
                      {t('保存权重')}
                    </Button>
                    {draftDirty ? (
                      <Tag color='orange' size='small'>
                        {t('有未保存的修改')}
                      </Tag>
                    ) : null}
                  </Space>
                  <Table
                    columns={columns}
                    dataSource={selectedScope.items}
                    rowKey='channel_id'
                    pagination={false}
                    loading={loading}
                    size='small'
                    scroll={{ x: 'max-content' }}
                  />
                  {isMobile ? (
                    <div
                      style={{
                        marginTop: 8,
                        fontSize: 12,
                        color: 'var(--semi-color-text-2)',
                      }}
                    >
                      {t('左右滑动表格可查看全部列')}
                    </div>
                  ) : null}
                  {metricsError ? (
                    <Banner
                      type='warning'
                      closeIcon={null}
                      description={t('容量指标加载失败，路由配置仍可编辑')}
                      style={{ marginTop: 12 }}
                    />
                  ) : null}
                </>
              ) : loading ? (
                <Spin size='small' />
              ) : loadError ? (
                <Banner type='danger' closeIcon={null} description={loadError}>
                  <Button size='small' onClick={() => void loadScopes()}>
                    {t('重试')}
                  </Button>
                </Banner>
              ) : (
                <Banner
                  type='info'
                  closeIcon={null}
                  description={t('暂无路由 Scope')}
                />
              )}
            </div>
          </div>
        </>
      )}
    </div>
  );
};

export default ChannelRouteScopeWorkbench;
