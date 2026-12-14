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

import { useState, useEffect, useRef } from 'react';
import { useTranslation } from 'react-i18next';
import { Button, Modal, Typography } from '@douyinfe/semi-ui';
import { IconEyeOpened } from '@douyinfe/semi-icons';
import { API } from '../../helpers/apiCore';
import {
  getTodayStartTimestamp,
  isAdmin,
  showError,
  showSuccess,
  timestamp2string,
  copy,
} from '../../helpers/utils';
import { getLogOther } from '../../helpers/log';
import {
  renderQuota,
  renderNumber,
  renderClaudeLogContent,
  renderLogContent,
  renderAudioModelPrice,
  renderClaudeModelPrice,
  renderModelPrice,
  renderTieredModelPrice,
} from '../../helpers/render';
import { ITEMS_PER_PAGE } from '../../constants';
import { useTableCompactMode } from '../common/useTableCompactMode';
import {
  getManageOperatorEntryDescriptor,
  getTopupAuditEntryDescriptors,
} from './logAuditInfo';
import {
  moveColumnKey,
  normalizeColumnOrder,
  reorderColumnKey,
} from './columnPreferences';
import { getResponsesRoutingResult } from '../../helpers/usageLogsResponsesCompact';
import { shouldIncludeResponsesRoutingColumn } from '../../helpers/usageLogsResponsesRoutingTrace';
import {
  ResponsesRoutingDetails,
  ResponsesRoutingUserSummaryDetails,
} from '../../components/table/usage-logs/ResponsesRoutingTrace';
import {
  getChannelHealthRoutingResult,
  shouldIncludeChannelHealthRoutingColumn,
} from '../../helpers/usageLogsChannelHealthRouting';
import { ChannelHealthRoutingDetails } from '../../components/table/usage-logs/ChannelHealthRoutingTrace';
const { Text } = Typography;

export const useLogsData = () => {
  const { t } = useTranslation();
  const logsRequestSeq = useRef(0);
  const logsAbortControllerRef = useRef(null);
  const logsInFlightRequestRef = useRef({ key: '', promise: null });
  const expandDataCacheRef = useRef({});
  const suppressedPageChangeRef = useRef(null);

  // Define column keys for selection
  const COLUMN_KEYS = {
    TIME: 'time',
    CHANNEL: 'channel',
    USERNAME: 'username',
    TOKEN: 'token',
    GROUP: 'group',
    TYPE: 'type',
    MODEL: 'model',
    REQUEST_UA: 'request_ua',
    REQUEST_HEADERS: 'request_headers',
    USE_TIME: 'use_time',
    ROUTING_RESULT: 'routing_result',
    CHANNEL_HEALTH: 'channel_health',
    PROMPT: 'prompt',
    COMPLETION: 'completion',
    COST: 'cost',
    RETRY: 'retry',
    IP: 'ip',
    DETAILS: 'details',
  };

  // Basic state
  const [logs, setLogs] = useState([]);
  const [showStat, setShowStat] = useState(false);
  const [loading, setLoading] = useState(false);
  const [loadingStat, setLoadingStat] = useState(false);
  const [activePage, setActivePage] = useState(1);
  const [logCount, setLogCount] = useState(0);
  const [pageSize, setPageSize] = useState(ITEMS_PER_PAGE);
  const [logType, setLogType] = useState(0);

  // User and admin
  const isAdminUser = isAdmin();
  // Role-specific storage key to prevent different roles from overwriting each other
  const STORAGE_KEY = isAdminUser
    ? 'logs-table-columns-admin'
    : 'logs-table-columns-user';
  const ORDER_STORAGE_KEY = isAdminUser
    ? 'logs-table-column-order-admin'
    : 'logs-table-column-order-user';
  const BILLING_DISPLAY_MODE_STORAGE_KEY = isAdminUser
    ? 'logs-billing-display-mode-admin'
    : 'logs-billing-display-mode-user';

  // Statistics state
  const [stat, setStat] = useState({
    quota: 0,
    rpm: 0,
    tpm: 0,
  });

  // Form state
  const [formApi, setFormApi] = useState(null);
  let now = new Date();
  const formInitValues = {
    username: '',
    token_name: '',
    model_name: '',
    channel: '',
    group: '',
    request_id: '',
    upstream_request_id: '',
    dateRange: [
      timestamp2string(getTodayStartTimestamp()),
      timestamp2string(now.getTime() / 1000 + 3600),
    ],
    logType: '0',
  };

  // Get default column visibility based on user role
  const getDefaultColumnVisibility = () => {
    return {
      [COLUMN_KEYS.TIME]: true,
      [COLUMN_KEYS.CHANNEL]: isAdminUser,
      [COLUMN_KEYS.USERNAME]: isAdminUser,
      [COLUMN_KEYS.TOKEN]: true,
      [COLUMN_KEYS.GROUP]: true,
      [COLUMN_KEYS.TYPE]: true,
      [COLUMN_KEYS.MODEL]: true,
      [COLUMN_KEYS.REQUEST_UA]: isAdminUser,
      [COLUMN_KEYS.REQUEST_HEADERS]: isAdminUser,
      [COLUMN_KEYS.USE_TIME]: true,
      [COLUMN_KEYS.ROUTING_RESULT]:
        shouldIncludeResponsesRoutingColumn(isAdminUser),
      [COLUMN_KEYS.CHANNEL_HEALTH]:
        shouldIncludeChannelHealthRoutingColumn(isAdminUser),
      [COLUMN_KEYS.PROMPT]: true,
      [COLUMN_KEYS.COMPLETION]: true,
      [COLUMN_KEYS.COST]: true,
      [COLUMN_KEYS.RETRY]: isAdminUser,
      [COLUMN_KEYS.IP]: true,
      [COLUMN_KEYS.DETAILS]: true,
    };
  };

  const getDefaultColumnOrder = () => [
    COLUMN_KEYS.TIME,
    COLUMN_KEYS.CHANNEL,
    COLUMN_KEYS.USERNAME,
    COLUMN_KEYS.TOKEN,
    COLUMN_KEYS.GROUP,
    COLUMN_KEYS.TYPE,
    COLUMN_KEYS.MODEL,
    COLUMN_KEYS.USE_TIME,
    COLUMN_KEYS.ROUTING_RESULT,
    COLUMN_KEYS.CHANNEL_HEALTH,
    COLUMN_KEYS.PROMPT,
    COLUMN_KEYS.COMPLETION,
    COLUMN_KEYS.COST,
    COLUMN_KEYS.REQUEST_UA,
    COLUMN_KEYS.REQUEST_HEADERS,
    COLUMN_KEYS.IP,
    COLUMN_KEYS.RETRY,
    COLUMN_KEYS.DETAILS,
  ];

  const getInitialVisibleColumns = () => {
    const defaults = getDefaultColumnVisibility();
    const savedColumns = localStorage.getItem(STORAGE_KEY);

    if (!savedColumns) {
      return defaults;
    }

    try {
      const parsed = JSON.parse(savedColumns);
      const merged = { ...defaults, ...parsed };

      if (!isAdminUser) {
        merged[COLUMN_KEYS.CHANNEL] = false;
        merged[COLUMN_KEYS.USERNAME] = false;
        merged[COLUMN_KEYS.RETRY] = false;
        merged[COLUMN_KEYS.REQUEST_UA] = false;
        merged[COLUMN_KEYS.REQUEST_HEADERS] = false;
        merged[COLUMN_KEYS.ROUTING_RESULT] = false;
        merged[COLUMN_KEYS.CHANNEL_HEALTH] = false;
      }

      return merged;
    } catch (e) {
      console.error('Failed to parse saved column preferences', e);
      return defaults;
    }
  };

  const getInitialColumnOrder = () => {
    const defaultOrder = getDefaultColumnOrder();
    const savedOrder = localStorage.getItem(ORDER_STORAGE_KEY);

    if (!savedOrder) {
      return defaultOrder;
    }

    try {
      return normalizeColumnOrder(JSON.parse(savedOrder), defaultOrder);
    } catch (e) {
      console.error('Failed to parse saved column order', e);
      return defaultOrder;
    }
  };

  const getInitialBillingDisplayMode = () => {
    const savedMode = localStorage.getItem(BILLING_DISPLAY_MODE_STORAGE_KEY);
    if (savedMode === 'price' || savedMode === 'ratio') {
      return savedMode;
    }
    return localStorage.getItem('quota_display_type') === 'TOKENS'
      ? 'ratio'
      : 'price';
  };

  // Column visibility state
  const [visibleColumns, setVisibleColumns] = useState(
    getInitialVisibleColumns,
  );
  const [columnOrder, setColumnOrder] = useState(getInitialColumnOrder);
  const [showColumnSelector, setShowColumnSelector] = useState(false);
  const [billingDisplayMode, setBillingDisplayMode] = useState(
    getInitialBillingDisplayMode,
  );

  // Compact mode
  const [compactMode, setCompactMode] = useTableCompactMode('logs');

  // User info modal state
  const [showUserInfo, setShowUserInfoModal] = useState(false);
  const [userInfoData, setUserInfoData] = useState(null);

  // Channel affinity usage cache stats modal state (admin only)
  const [
    showChannelAffinityUsageCacheModal,
    setShowChannelAffinityUsageCacheModal,
  ] = useState(false);
  const [channelAffinityUsageCacheTarget, setChannelAffinityUsageCacheTarget] =
    useState(null);

  // Edit user modal state
  const [showEditUser, setShowEditUser] = useState(false);
  const [editingUser, setEditingUser] = useState({
    id: undefined,
  });

  // Payload content modal state
  const [showPayloadContentModal, setShowPayloadContentModal] = useState(false);
  const [payloadContentTarget, setPayloadContentTarget] = useState(null);

  // Initialize default column visibility
  const initDefaultColumns = () => {
    const defaults = getDefaultColumnVisibility();
    const defaultOrder = getDefaultColumnOrder();
    setVisibleColumns(defaults);
    setColumnOrder(defaultOrder);
    localStorage.setItem(STORAGE_KEY, JSON.stringify(defaults));
    localStorage.setItem(ORDER_STORAGE_KEY, JSON.stringify(defaultOrder));
  };

  // Handle column visibility change
  const handleColumnVisibilityChange = (columnKey, checked) => {
    const updatedColumns = { ...visibleColumns, [columnKey]: checked };
    setVisibleColumns(updatedColumns);
  };

  const handleColumnOrderChange = (columnKey, direction, movableKeys) => {
    setColumnOrder((currentOrder) => {
      const normalizedOrder = normalizeColumnOrder(
        currentOrder,
        getDefaultColumnOrder(),
      );
      return moveColumnKey(normalizedOrder, columnKey, direction, movableKeys);
    });
  };

  const handleColumnOrderReorder = (
    sourceKey,
    targetKey,
    position,
    movableKeys,
  ) => {
    setColumnOrder((currentOrder) => {
      const normalizedOrder = normalizeColumnOrder(
        currentOrder,
        getDefaultColumnOrder(),
      );
      return reorderColumnKey(
        normalizedOrder,
        sourceKey,
        targetKey,
        position,
        movableKeys,
      );
    });
  };

  // Handle "Select All" checkbox
  const handleSelectAll = (checked) => {
    const allKeys = Object.keys(COLUMN_KEYS).map((key) => COLUMN_KEYS[key]);
    const updatedColumns = {};

    allKeys.forEach((key) => {
      if (
        (key === COLUMN_KEYS.CHANNEL ||
          key === COLUMN_KEYS.USERNAME ||
          key === COLUMN_KEYS.REQUEST_UA ||
          key === COLUMN_KEYS.REQUEST_HEADERS ||
          key === COLUMN_KEYS.ROUTING_RESULT ||
          key === COLUMN_KEYS.CHANNEL_HEALTH ||
          key === COLUMN_KEYS.RETRY) &&
        !isAdminUser
      ) {
        updatedColumns[key] = false;
      } else {
        updatedColumns[key] = checked;
      }
    });

    setVisibleColumns(updatedColumns);
  };

  // Persist column settings to the role-specific STORAGE_KEY
  useEffect(() => {
    if (Object.keys(visibleColumns).length > 0) {
      localStorage.setItem(STORAGE_KEY, JSON.stringify(visibleColumns));
    }
  }, [visibleColumns]);

  useEffect(() => {
    if (columnOrder.length > 0) {
      localStorage.setItem(ORDER_STORAGE_KEY, JSON.stringify(columnOrder));
    }
  }, [columnOrder]);

  useEffect(() => {
    return () => {
      if (logsAbortControllerRef.current) {
        logsAbortControllerRef.current.abort();
      }
    };
  }, []);

  useEffect(() => {
    expandDataCacheRef.current = {};
    localStorage.setItem(BILLING_DISPLAY_MODE_STORAGE_KEY, billingDisplayMode);
  }, [BILLING_DISPLAY_MODE_STORAGE_KEY, billingDisplayMode]);

  // 获取表单值的辅助函数，确保所有值都是字符串
  const getFormValues = () => {
    const formValues = formApi ? formApi.getValues() : {};

    let start_timestamp = timestamp2string(getTodayStartTimestamp());
    let end_timestamp = timestamp2string(now.getTime() / 1000 + 3600);

    if (
      formValues.dateRange &&
      Array.isArray(formValues.dateRange) &&
      formValues.dateRange.length === 2
    ) {
      start_timestamp = formValues.dateRange[0];
      end_timestamp = formValues.dateRange[1];
    }

    return {
      username: formValues.username || '',
      token_name: formValues.token_name || '',
      model_name: formValues.model_name || '',
      start_timestamp,
      end_timestamp,
      channel: formValues.channel || '',
      group: formValues.group || '',
      request_id: formValues.request_id || '',
      upstream_request_id: formValues.upstream_request_id || '',
      logType: formValues.logType ? parseInt(formValues.logType) : 0,
    };
  };

  const buildLogFilterPayload = (overrideLogType = null) => {
    const values = getFormValues();
    const currentLogType =
      overrideLogType !== null
        ? overrideLogType
        : values.logType !== undefined
          ? values.logType
          : logType;

    return {
      type: currentLogType,
      username: values.username,
      token_name: values.token_name,
      model_name: values.model_name,
      start_timestamp: Date.parse(values.start_timestamp) / 1000,
      end_timestamp: Date.parse(values.end_timestamp) / 1000,
      channel: values.channel ? parseInt(values.channel, 10) : 0,
      group: values.group,
      request_id: values.request_id,
      upstream_request_id: values.upstream_request_id,
    };
  };

  const buildPayloadMetaText = (prefix, other) => {
    const contentType = other?.[`${prefix}_content_type`];
    const byteSize = other?.[`${prefix}_content_bytes`];
    const flags = [];
    if (contentType) {
      flags.push(contentType);
    }
    if (byteSize) {
      flags.push(`${byteSize} bytes`);
    }
    if (other?.[`${prefix}_content_truncated`]) {
      flags.push(t('已截断'));
    }
    if (other?.[`${prefix}_content_omitted`]) {
      flags.push(t('已省略二进制内容'));
    }
    return flags.join(' | ');
  };

  const hasPayloadAuditField = (other, prefix) => {
    if (!other) {
      return false;
    }
    return [
      `${prefix}_content`,
      `${prefix}_content_type`,
      `${prefix}_content_bytes`,
      `${prefix}_content_truncated`,
      `${prefix}_content_omitted`,
    ].some((key) => Object.prototype.hasOwnProperty.call(other, key));
  };

  // Statistics functions
  const getLogSelfStat = async () => {
    const {
      token_name,
      model_name,
      start_timestamp,
      end_timestamp,
      group,
      logType: formLogType,
    } = getFormValues();
    const currentLogType = formLogType !== undefined ? formLogType : logType;
    let localStartTimestamp = Date.parse(start_timestamp) / 1000;
    let localEndTimestamp = Date.parse(end_timestamp) / 1000;
    let url = `/api/log/self/stat?type=${currentLogType}&token_name=${token_name}&model_name=${model_name}&start_timestamp=${localStartTimestamp}&end_timestamp=${localEndTimestamp}&group=${group}`;
    url = encodeURI(url);
    let res = await API.get(url);
    const { success, message, data } = res.data;
    if (success) {
      setStat(data);
    } else {
      showError(message);
    }
  };

  const getLogStat = async () => {
    const {
      username,
      token_name,
      model_name,
      start_timestamp,
      end_timestamp,
      channel,
      group,
      logType: formLogType,
    } = getFormValues();
    const currentLogType = formLogType !== undefined ? formLogType : logType;
    let localStartTimestamp = Date.parse(start_timestamp) / 1000;
    let localEndTimestamp = Date.parse(end_timestamp) / 1000;
    let url = `/api/log/stat?type=${currentLogType}&username=${username}&token_name=${token_name}&model_name=${model_name}&start_timestamp=${localStartTimestamp}&end_timestamp=${localEndTimestamp}&channel=${channel}&group=${group}`;
    url = encodeURI(url);
    let res = await API.get(url);
    const { success, message, data } = res.data;
    if (success) {
      setStat(data);
    } else {
      showError(message);
    }
  };

  const handleEyeClick = async () => {
    if (loadingStat) {
      return;
    }
    setLoadingStat(true);
    try {
      if (isAdminUser) {
        await getLogStat();
      } else {
        await getLogSelfStat();
      }
      setShowStat(true);
    } catch (error) {
      showError(error?.message || t('查询统计数据失败'));
    } finally {
      setLoadingStat(false);
    }
  };

  // User info function
  const showUserInfoFunc = async (userId) => {
    if (!isAdminUser) {
      return;
    }
    const res = await API.get(`/api/user/${userId}`);
    const { success, message, data } = res.data;
    if (success) {
      setUserInfoData(data);
      setShowUserInfoModal(true);
    } else {
      showError(message);
    }
  };

  const openChannelAffinityUsageCacheModal = (affinity) => {
    const a = affinity || {};
    setChannelAffinityUsageCacheTarget({
      rule_name: a.rule_name || a.reason || '',
      using_group: a.using_group || '',
      key_hint: a.key_hint || '',
      key_fp: a.key_fp || '',
    });
    setShowChannelAffinityUsageCacheModal(true);
  };

  const openPayloadContentModal = ({
    title,
    content,
    contentType,
    metaText,
    requestId,
    requestPath,
    modelName,
  }) => {
    setPayloadContentTarget({
      title,
      content,
      contentType,
      metaText,
      requestId,
      requestPath,
      modelName,
    });
    setShowPayloadContentModal(true);
  };

  const closePayloadContentModal = () => {
    setShowPayloadContentModal(false);
    setPayloadContentTarget(null);
  };

  const openEditUserPanel = (userId) => {
    if (!isAdminUser) {
      return;
    }
    if (!userId) {
      showError(t('用户信息缺失'));
      return;
    }
    setEditingUser({ id: userId });
    setShowEditUser(true);
  };

  const closeEditUserPanel = () => {
    setShowEditUser(false);
    setEditingUser({
      id: undefined,
    });
  };

  const requestConversionDisplayValue = (conversionChain) => {
    const chain = Array.isArray(conversionChain)
      ? conversionChain.filter(Boolean)
      : [];
    if (chain.length <= 1) {
      return t('原生格式');
    }
    return `${chain.join(' -> ')}`;
  };

  const addResponsesRoutingDetails = (entries, other) => {
    if (!isAdminUser && other?.responses_routing_summary) {
      entries.push({
        key: t('Responses 路由'),
        value: (
          <ResponsesRoutingUserSummaryDetails
            summary={other.responses_routing_summary}
            t={t}
          />
        ),
      });
      return;
    }
    const result = getResponsesRoutingResult(other);
    if (!result) {
      return;
    }

    entries.push({
      key: t('Responses 路由'),
      value: <ResponsesRoutingDetails other={other} t={t} />,
    });
  };

  const addChannelHealthRoutingDetails = (entries, other) => {
    const result = getChannelHealthRoutingResult(other);
    if (!result) {
      return;
    }

    entries.push({
      key: t('渠道健康'),
      value: <ChannelHealthRoutingDetails other={other} t={t} />,
    });
  };

  const buildLogExpandData = (log) => {
    const other = getLogOther(log.other);
    const expandDataLocal = [];

    if (isAdminUser && (log.type === 0 || log.type === 2 || log.type === 6)) {
      expandDataLocal.push({
        key: t('渠道信息'),
        value: `${log.channel} - ${log.channel_name || t('[未知]')}`,
      });
    }
    if (log.request_id) {
      expandDataLocal.push({
        key: t('Request ID'),
        value: log.request_id,
      });
    }
    if (other?.ws || other?.audio) {
      expandDataLocal.push({
        key: t('语音输入'),
        value: other.audio_input,
      });
      expandDataLocal.push({
        key: t('语音输出'),
        value: other.audio_output,
      });
      expandDataLocal.push({
        key: t('文字输入'),
        value: other.text_input,
      });
      expandDataLocal.push({
        key: t('文字输出'),
        value: other.text_output,
      });
    }
    if (other?.cache_tokens > 0) {
      expandDataLocal.push({
        key: t('缓存 Tokens'),
        value: other.cache_tokens,
      });
    }
    if (other?.cache_creation_tokens > 0) {
      expandDataLocal.push({
        key: t('缓存创建 Tokens'),
        value: other.cache_creation_tokens,
      });
    }
    if (log.type === 2) {
      if (other?.billing_mode !== 'tiered_expr') {
        expandDataLocal.push({
          key: t('日志详情'),
          value: other?.claude
            ? renderClaudeLogContent({
                ...other,
                displayMode: billingDisplayMode,
              })
            : renderLogContent({
                ...other,
                displayMode: billingDisplayMode,
              }),
        });
      }
      if (log?.content) {
        expandDataLocal.push({
          key: t('其他详情'),
          value: log.content,
        });
      }
      if (isAdminUser && other?.reject_reason) {
        expandDataLocal.push({
          key: t('拦截原因'),
          value: other.reject_reason,
        });
      }
    }
    const hasRequestPayload = hasPayloadAuditField(other, 'request');
    const hasResponsePayload = hasPayloadAuditField(other, 'response');
    if (hasRequestPayload || hasResponsePayload) {
      const payloadEntries = [];
      if (hasRequestPayload) {
        const requestMetaText = buildPayloadMetaText('request', other);
        payloadEntries.push(
          <div key='request' className='usage-log-payload-entry'>
            <div className='usage-log-payload-entry-header'>
              <Text strong>{t('请求内容')}</Text>
              <Button
                theme='light'
                type='primary'
                size='small'
                icon={<IconEyeOpened />}
                className='usage-log-payload-entry-button'
                onClick={(event) => {
                  event.stopPropagation();
                  openPayloadContentModal({
                    title: t('请求内容'),
                    content: other.request_content,
                    contentType: other.request_content_type,
                    metaText: requestMetaText,
                    requestId: log.request_id,
                    requestPath: other.request_path,
                    modelName: log.model_name,
                  });
                }}
              >
                {t('查看内容')}
              </Button>
            </div>
            {requestMetaText ? (
              <Text
                type='tertiary'
                size='small'
                className='usage-log-payload-entry-meta'
              >
                {requestMetaText}
              </Text>
            ) : null}
          </div>,
        );
      }
      if (hasResponsePayload) {
        const responseMetaText = buildPayloadMetaText('response', other);
        payloadEntries.push(
          <div key='response' className='usage-log-payload-entry'>
            <div className='usage-log-payload-entry-header'>
              <Text strong>{t('返回内容')}</Text>
              <Button
                theme='light'
                type='primary'
                size='small'
                icon={<IconEyeOpened />}
                className='usage-log-payload-entry-button'
                onClick={(event) => {
                  event.stopPropagation();
                  openPayloadContentModal({
                    title: t('返回内容'),
                    content: other.response_content,
                    contentType: other.response_content_type,
                    metaText: responseMetaText,
                    requestId: log.request_id,
                    requestPath: other.request_path,
                    modelName: log.model_name,
                  });
                }}
              >
                {t('查看内容')}
              </Button>
            </div>
            {responseMetaText ? (
              <Text
                type='tertiary'
                size='small'
                className='usage-log-payload-entry-meta'
              >
                {responseMetaText}
              </Text>
            ) : null}
          </div>,
        );
      }
      expandDataLocal.push({
        key: t('内容日志'),
        value: <div className='usage-log-payload-group'>{payloadEntries}</div>,
      });
    }
    if (log.type === 2) {
      const modelMapped =
        other?.is_model_mapped &&
        other?.upstream_model_name &&
        other?.upstream_model_name !== '';
      if (modelMapped) {
        expandDataLocal.push({
          key: t('请求并计费模型'),
          value: log.model_name,
        });
        expandDataLocal.push({
          key: t('实际模型'),
          value: other.upstream_model_name,
        });
      }

      const isViolationFeeLog =
        other?.violation_fee === true ||
        Boolean(other?.violation_fee_code) ||
        Boolean(other?.violation_fee_marker);

      if (!isViolationFeeLog && other?.billing_mode !== 'tiered_expr') {
        const logOpts = {
          ...other,
          prompt_tokens: log.prompt_tokens,
          completion_tokens: log.completion_tokens,
          displayMode: billingDisplayMode,
        };
        let content = '';
        if (other?.ws || other?.audio) {
          content = renderAudioModelPrice(logOpts);
        } else if (other?.claude) {
          content = renderClaudeModelPrice(logOpts);
        } else {
          content = renderModelPrice(logOpts);
        }
        expandDataLocal.push({
          key: t('计费过程'),
          value: content,
        });
      }
      if (other?.reasoning_effort) {
        expandDataLocal.push({
          key: t('Reasoning Effort'),
          value: other.reasoning_effort,
        });
      }
      if (other?.billing_mode === 'tiered_expr' && other?.expr_b64) {
        expandDataLocal.push({
          key: t('计费过程'),
          value: renderTieredModelPrice({
            ...other,
            prompt_tokens: log.prompt_tokens,
            completion_tokens: log.completion_tokens,
          }),
        });
      }
    }
    if (log.type === 6) {
      if (other?.task_id) {
        expandDataLocal.push({
          key: t('任务ID'),
          value: other.task_id,
        });
      }
      if (other?.reason) {
        expandDataLocal.push({
          key: t('失败原因'),
          value: (
            <div className='usage-log-expand-text-block'>{other.reason}</div>
          ),
        });
      }
    }
    if (other?.request_path) {
      expandDataLocal.push({
        key: t('客户端路径'),
        value: other.request_path,
      });
    }
    if (isAdminUser && other?.upstream_request_path) {
      expandDataLocal.push({
        key: t('上游路径'),
        value: other.upstream_request_path,
      });
    }
    if (
      (shouldIncludeResponsesRoutingColumn(isAdminUser) ||
        (!isAdminUser && other?.responses_routing_summary)) &&
      (log.type === 2 || log.type === 5)
    ) {
      addResponsesRoutingDetails(expandDataLocal, other);
    }
    if (
      shouldIncludeChannelHealthRoutingColumn(isAdminUser) &&
      (log.type === 2 || log.type === 5)
    ) {
      addChannelHealthRoutingDetails(expandDataLocal, other);
    }
    if (other?.billing_source === 'subscription') {
      const planId = other?.subscription_plan_id;
      const planTitle = other?.subscription_plan_title || '';
      const subscriptionId = other?.subscription_id;
      const unit = t('额度');
      const pre = other?.subscription_pre_consumed ?? 0;
      const postDelta = other?.subscription_post_delta ?? 0;
      const finalConsumed = other?.subscription_consumed ?? pre + postDelta;
      const remain = other?.subscription_remain;
      const total = other?.subscription_total;
      if (planId) {
        expandDataLocal.push({
          key: t('订阅套餐'),
          value: `#${planId} ${planTitle}`.trim(),
        });
      }
      if (subscriptionId) {
        expandDataLocal.push({
          key: t('订阅实例'),
          value: `#${subscriptionId}`,
        });
      }
      const settlementLines = [
        t('预扣：{{value}}', { value: pre + ' ' + unit }),
        t('结算差额：{{value}}', {
          value: (postDelta > 0 ? '+' : '') + postDelta + ' ' + unit,
        }),
        t('最终抵扣：{{value}}', {
          value: finalConsumed + ' ' + unit,
        }),
      ].join('\n');
      expandDataLocal.push({
        key: t('订阅结算'),
        value: (
          <div className='usage-log-expand-preline'>{settlementLines}</div>
        ),
      });
      if (remain !== undefined && total !== undefined) {
        expandDataLocal.push({
          key: t('订阅剩余'),
          value: `${remain}/${total} ${unit}`,
        });
      }
      expandDataLocal.push({
        key: t('订阅说明'),
        value: t(
          'token 会按倍率换算成“额度/次数”，请求结束后再做差额结算（补扣/返还）。',
        ),
      });
    }
    if (isAdminUser && log.type !== 6 && log.type !== 1) {
      expandDataLocal.push({
        key: t('请求转换'),
        value: requestConversionDisplayValue(other?.request_conversion),
      });
    }
    if (isAdminUser && log.type !== 6 && log.type !== 1) {
      expandDataLocal.push({
        key: t('计费模式'),
        value: other?.admin_info?.local_count_tokens
          ? t('本地计费')
          : t('上游返回'),
      });
    }
    if (isAdminUser && log.type === 1) {
      const topupAuditEntries = getTopupAuditEntryDescriptors({
        isAdminUser,
        logType: log.type,
        adminInfo: other?.admin_info,
        t,
      });
      topupAuditEntries.forEach((entry) => {
        expandDataLocal.push({
          key: entry.key,
          value: entry.warning ? (
            <span style={{ color: 'var(--semi-color-warning)' }}>
              {entry.value}
            </span>
          ) : (
            entry.value
          ),
        });
      });
    }
    const manageOperatorEntry = getManageOperatorEntryDescriptor({
      isAdminUser,
      logType: log.type,
      adminInfo: other?.admin_info,
      t,
    });
    if (manageOperatorEntry) {
      expandDataLocal.push(manageOperatorEntry);
    }
    expandDataLocal.push({
      key: t('操作'),
      value: (
        <Button
          theme='light'
          type='danger'
          size='small'
          className='usage-log-delete-button'
          onClick={(event) => {
            event.stopPropagation();
            confirmDeleteLog(log);
          }}
        >
          {t('删除')}
        </Button>
      ),
    });

    return expandDataLocal;
  };

  const getLogExpandData = (log) => {
    if (!log?.key) {
      return [];
    }
    if (!expandDataCacheRef.current[log.key]) {
      expandDataCacheRef.current[log.key] = buildLogExpandData(log);
    }
    return expandDataCacheRef.current[log.key];
  };

  // Format logs data
  const setLogsFormat = (logs) => {
    expandDataCacheRef.current = {};
    setLogs(
      logs.map((log) => ({
        ...log,
        timestamp2string: timestamp2string(log.created_at),
        key: log.id,
      })),
    );
  };

  // Load logs function
  const loadLogs = async (startIdx, pageSize, customLogType = null) => {
    let url = '';
    const {
      username,
      token_name,
      model_name,
      start_timestamp,
      end_timestamp,
      channel,
      group,
      request_id,
      upstream_request_id,
      logType: formLogType,
    } = getFormValues();

    const currentLogType =
      customLogType !== null
        ? customLogType
        : formLogType !== undefined
          ? formLogType
          : logType;

    const localStartTimestamp = Date.parse(start_timestamp) / 1000;
    const localEndTimestamp = Date.parse(end_timestamp) / 1000;
    if (isAdminUser) {
      url = `/api/log/?p=${startIdx}&page_size=${pageSize}&type=${currentLogType}&username=${username}&token_name=${token_name}&model_name=${model_name}&start_timestamp=${localStartTimestamp}&end_timestamp=${localEndTimestamp}&channel=${channel}&group=${group}&request_id=${request_id}&upstream_request_id=${upstream_request_id}`;
    } else {
      url = `/api/log/self/?p=${startIdx}&page_size=${pageSize}&type=${currentLogType}&token_name=${token_name}&model_name=${model_name}&start_timestamp=${localStartTimestamp}&end_timestamp=${localEndTimestamp}&group=${group}&request_id=${request_id}&upstream_request_id=${upstream_request_id}`;
    }
    url = encodeURI(url);

    if (
      logsInFlightRequestRef.current.key === url &&
      logsInFlightRequestRef.current.promise
    ) {
      return logsInFlightRequestRef.current.promise;
    }

    const requestSeq = ++logsRequestSeq.current;
    setLoading(true);
    if (logsAbortControllerRef.current) {
      logsAbortControllerRef.current.abort();
    }
    const abortController = new AbortController();
    logsAbortControllerRef.current = abortController;

    try {
      const requestPromise = API.get(url, {
        signal: abortController.signal,
        skipErrorHandler: true,
        disableDuplicate: true,
      });
      logsInFlightRequestRef.current = { key: url, promise: requestPromise };
      const res = await requestPromise;
      if (requestSeq !== logsRequestSeq.current) {
        return;
      }
      const { success, message, data } = res.data;
      if (success) {
        const newPageData = data.items;
        setActivePage(data.page);
        setPageSize(data.page_size);
        setLogCount(data.total);

        setLogsFormat(newPageData);
      } else {
        showError(message);
      }
    } catch (error) {
      if (error?.code !== 'ERR_CANCELED') {
        showError(error?.message || t('查询日志失败'));
      }
    } finally {
      if (requestSeq === logsRequestSeq.current) {
        logsAbortControllerRef.current = null;
        setLoading(false);
      }
      if (logsInFlightRequestRef.current.key === url) {
        logsInFlightRequestRef.current = { key: '', promise: null };
      }
    }
  };

  // Page handlers
  const handlePageChange = (page) => {
    if (suppressedPageChangeRef.current === page) {
      suppressedPageChangeRef.current = null;
      return;
    }
    if (page === activePage) {
      return;
    }
    setActivePage(page);
    loadLogs(page, pageSize).then((r) => {});
  };

  const handlePageSizeChange = async (size) => {
    localStorage.setItem('page-size', size + '');
    suppressedPageChangeRef.current = 1;
    setTimeout(() => {
      if (suppressedPageChangeRef.current === 1) {
        suppressedPageChangeRef.current = null;
      }
    }, 0);
    setPageSize(size);
    setActivePage(1);
    loadLogs(1, size)
      .then()
      .catch((reason) => {
        showError(reason);
      });
  };

  // Refresh function
  const refresh = async (page = 1, options = {}) => {
    const targetPage = Number.isInteger(page) ? page : 1;
    const shouldRefreshStat = options?.refreshStats ?? showStat;
    setActivePage(targetPage);
    await loadLogs(targetPage, pageSize);
    if (shouldRefreshStat) {
      await handleEyeClick();
    }
  };

  const deleteLog = async (record) => {
    if (!record?.id) {
      showError(t('无效的日志记录'));
      return;
    }
    try {
      const endpoint = isAdminUser
        ? `/api/log/${record.id}`
        : `/api/log/self/${record.id}`;
      const res = await API.delete(endpoint);
      const { success, message } = res.data;
      if (!success) {
        showError(message);
        return;
      }
      showSuccess(t('日志已删除'));
      await loadLogs(activePage, pageSize);
      if (showStat) {
        await handleEyeClick();
      }
    } catch (error) {
      showError(error?.message || t('删除日志失败'));
    }
  };

  const confirmDeleteLog = (record) => {
    Modal.confirm({
      title: t('确认删除日志'),
      content: t('删除后无法恢复，确定继续吗？'),
      okText: t('删除'),
      cancelText: t('取消'),
      okType: 'danger',
      onOk: async () => {
        await deleteLog(record);
      },
    });
  };

  const batchDeleteLogs = () => {
    const payload = buildLogFilterPayload();
    const endpoint = isAdminUser
      ? '/api/log/batch_delete'
      : '/api/log/self/batch_delete';
    Modal.confirm({
      title: t('确认批量删除日志'),
      content: t(
        '将按当前筛选条件批量删除日志，至少包含当前时间范围。此操作不可恢复。',
      ),
      okText: t('批量删除'),
      cancelText: t('取消'),
      okType: 'danger',
      onOk: async () => {
        try {
          const res = await API.post(endpoint, payload);
          const { success, message, data } = res.data;
          if (!success) {
            showError(message);
            return;
          }
          showSuccess(
            t('已删除 {{count}} 条日志', { count: data?.deleted || 0 }),
          );
          await loadLogs(1, pageSize);
          if (showStat) {
            await handleEyeClick();
          }
        } catch (error) {
          showError(error?.message || t('批量删除日志失败'));
        }
      },
    });
  };

  // Copy text function
  const copyText = async (e, text) => {
    e.stopPropagation();
    if (await copy(text)) {
      showSuccess(t('已复制：') + text);
    } else {
      Modal.error({ title: t('无法复制到剪贴板，请手动复制'), content: text });
    }
  };

  // Initialize data
  useEffect(() => {
    const localPageSize =
      parseInt(localStorage.getItem('page-size')) || ITEMS_PER_PAGE;
    setPageSize(localPageSize);
    loadLogs(activePage, localPageSize)
      .then()
      .catch((reason) => {
        showError(reason);
      });
  }, []);

  // Check if any record has expandable content
  const hasExpandableRows = () => {
    return logs.length > 0;
  };

  return {
    // Basic state
    logs,
    getLogExpandData,
    showStat,
    loading,
    loadingStat,
    activePage,
    logCount,
    pageSize,
    logType,
    stat,
    isAdminUser,

    // Form state
    formApi,
    setFormApi,
    formInitValues,
    getFormValues,

    // Column visibility
    visibleColumns,
    columnOrder,
    showColumnSelector,
    setShowColumnSelector,
    billingDisplayMode,
    setBillingDisplayMode,
    handleColumnVisibilityChange,
    handleColumnOrderChange,
    handleColumnOrderReorder,
    handleSelectAll,
    initDefaultColumns,
    COLUMN_KEYS,

    // Compact mode
    compactMode,
    setCompactMode,

    // User info modal
    showUserInfo,
    setShowUserInfoModal,
    userInfoData,
    showUserInfoFunc,

    // Channel affinity usage cache stats modal
    showChannelAffinityUsageCacheModal,
    setShowChannelAffinityUsageCacheModal,
    channelAffinityUsageCacheTarget,
    openChannelAffinityUsageCacheModal,

    // Edit user modal
    showEditUser,
    editingUser,
    openEditUserPanel,
    closeEditUserPanel,
    showPayloadContentModal,
    setShowPayloadContentModal,
    payloadContentTarget,
    openPayloadContentModal,
    closePayloadContentModal,

    // Functions
    loadLogs,
    handlePageChange,
    handlePageSizeChange,
    refresh,
    batchDeleteLogs,
    copyText,
    handleEyeClick,
    setLogsFormat,
    hasExpandableRows,
    setLogType,

    // Translation
    t,
  };
};
