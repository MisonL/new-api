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

import React from 'react';
import {
  Avatar,
  Button,
  Space,
  Tag,
  Tooltip,
  Popover,
  Typography,
} from '@douyinfe/semi-ui';
import { stringToColor } from '../../../helpers/color';
import { getLogOther, getLogPromptCacheStats } from '../../../helpers/log';
import {
  renderGroup,
  renderQuota,
  renderModelTag,
  renderModelPriceSimple,
  renderTieredModelPriceSimple,
} from '../../../helpers/render';
import { IconHelpCircle } from '@douyinfe/semi-icons';
import { CircleAlert, Copy as CopyIcon, Route, Sparkles } from 'lucide-react';
import { shouldShowLogIp } from '../../../hooks/usage-logs/logAuditInfo';
import {
  buildRequestHeaderAuditLines,
  formatRequestHeaderPolicyMode,
  getAppliedHeaderKeys,
  getAppliedUserAgent,
  isUserAgentHeaderKey,
  normalizeRequestHeaderPolicyFromLogOther,
} from '../../../hooks/usage-logs/headerAuditInfo';
import { copy, showError, showSuccess } from '../../../helpers/utils';
import { shouldRenderResponsesCompactTag } from '../../../helpers/usageLogsResponsesCompact';
import { shouldIncludeResponsesRoutingColumn } from '../../../helpers/usageLogsResponsesRoutingTrace';
import { shouldIncludeChannelHealthRoutingColumn } from '../../../helpers/usageLogsChannelHealthRouting';
import { ResponsesRoutingResult } from './ResponsesRoutingTrace';
import { ChannelHealthRoutingResult } from './ChannelHealthRoutingTrace';

const colors = [
  'amber',
  'blue',
  'cyan',
  'green',
  'grey',
  'indigo',
  'light-blue',
  'lime',
  'orange',
  'pink',
  'purple',
  'red',
  'teal',
  'violet',
  'yellow',
];

function formatRatio(ratio) {
  if (ratio === undefined || ratio === null) {
    return '-';
  }
  if (typeof ratio === 'number') {
    return ratio.toFixed(4);
  }
  return String(ratio);
}

function buildChannelAffinityTooltip(affinity, t) {
  if (!affinity) {
    return null;
  }

  const keySource = affinity.key_source || '-';
  const keyPath = affinity.key_path || affinity.key_key || '-';
  const keyHint = affinity.key_hint || '';
  const keyFp = affinity.key_fp ? `#${affinity.key_fp}` : '';
  const keyText = `${keySource}:${keyPath}${keyFp}`;

  const lines = [
    t('渠道亲和性'),
    t('规则：{{value}}', { value: affinity.rule_name || '-' }),
    t('分组：{{value}}', { value: affinity.selected_group || '-' }),
    t('Key：{{value}}', { value: keyText }),
    ...(keyHint ? [t('Key 摘要：{{value}}', { value: keyHint })] : []),
  ];

  return (
    <div style={{ lineHeight: 1.6, display: 'flex', flexDirection: 'column' }}>
      {lines.map((line, i) => (
        <div key={i}>{line}</div>
      ))}
    </div>
  );
}

function formatChannelStatus(status, t) {
  switch (Number(status)) {
    case 1:
      return t('已启用');
    case 2:
      return t('已禁用');
    case 3:
      return t('自动禁用');
    default:
      return t('未知状态');
  }
}

function normalizeDisplayValue(value) {
  if (value === undefined || value === null || value === '') {
    return '';
  }
  return String(value).trim();
}

function addChannelInfoRow(rows, label, value, options = {}) {
  const normalized = normalizeDisplayValue(value);
  if (!normalized) {
    return;
  }
  rows.push({
    label,
    value: normalized,
    className: options.className || '',
    isCode: Boolean(options.isCode),
  });
}

function renderChannelInfoSection({ key, title, rows }) {
  if (!rows.length) {
    return null;
  }

  return (
    <div
      key={key}
      className={`usage-log-channel-tooltip-section usage-log-channel-tooltip-section-${key}`}
    >
      <div className='usage-log-channel-tooltip-section-title'>
        <span
          className={`usage-log-header-audit-label-tag usage-log-channel-tooltip-label-tag usage-log-channel-tooltip-label-tag-${key}`}
        >
          {title}
        </span>
      </div>
      <div className='usage-log-channel-tooltip-row-grid'>
        {rows.map(({ label, value, className, isCode }) => (
          <div
            className='usage-log-channel-tooltip-row'
            key={`${key}-${label}`}
          >
            <span className='usage-log-channel-tooltip-label'>{label}</span>
            {isCode ? (
              <code
                className={[
                  'usage-log-channel-tooltip-value',
                  'is-code',
                  className,
                ]
                  .filter(Boolean)
                  .join(' ')}
              >
                {value}
              </code>
            ) : (
              <span
                className={['usage-log-channel-tooltip-value', className]
                  .filter(Boolean)
                  .join(' ')}
              >
                {value}
              </span>
            )}
          </div>
        ))}
      </div>
    </div>
  );
}

function renderChannelInfoTooltip(record, options, t) {
  const detail = record?.channel_detail || {};
  const other = getLogOther(record?.other);
  const policy = getRequestHeaderPolicy(record);
  const routeText = normalizeDisplayValue(
    options?.routeText || record?.channel,
  );
  const channelName =
    detail.name || record?.channel_name || other?.channel_name || t('未知渠道');
  const channelType = detail.type_name
    ? `${detail.type_name}${detail.type ? ` (#${detail.type})` : ''}`
    : detail.type
      ? `#${detail.type}`
      : '';
  const modelsCount = Number(detail.models_count || 0);
  const multiKeyText =
    detail.is_multi_key || options?.isMultiKey
      ? `${t('是')}${detail.multi_key_size ? ` / ${t('共')} ${detail.multi_key_size}` : ''}`
      : '';
  const selectedKeyText =
    Number.isInteger(options?.multiKeyIndex) && options.multiKeyIndex >= 0
      ? `#${options.multiKeyIndex}`
      : '';
  const userAgent = getAppliedUserAgent(policy);
  const headerKeys = getAppliedHeaderKeys(policy);
  const basicRows = [];
  const routeRows = [];
  const policyRows = [];
  const dispatchRows = [];

  addChannelInfoRow(basicRows, `${t('渠道')} ID`, record?.channel || detail.id);
  addChannelInfoRow(basicRows, t('类型'), channelType);
  if (detail.status !== undefined && detail.status !== null) {
    addChannelInfoRow(
      basicRows,
      t('状态'),
      formatChannelStatus(detail.status, t),
    );
  }
  addChannelInfoRow(basicRows, t('标签'), detail.tag);
  addChannelInfoRow(basicRows, t('分组'), detail.group);
  if (modelsCount > 0) {
    addChannelInfoRow(basicRows, t('模型'), `${modelsCount}`);
  }
  addChannelInfoRow(routeRows, t('API地址'), detail.base_url, {
    isCode: true,
  });
  addChannelInfoRow(routeRows, t('默认测试模型'), detail.test_model, {
    isCode: true,
  });
  addChannelInfoRow(routeRows, t('本次路由'), routeText, {
    isCode: true,
  });
  addChannelInfoRow(routeRows, t('客户端路径'), other?.request_path, {
    isCode: true,
  });
  addChannelInfoRow(routeRows, t('上游路径'), other?.upstream_request_path, {
    isCode: true,
  });
  addChannelInfoRow(
    policyRows,
    t('请求头策略'),
    formatRequestHeaderPolicyMode(policy?.mode, t),
  );
  addChannelInfoRow(policyRows, t('请求头模板'), policy?.header_profile_id);
  addChannelInfoRow(policyRows, t('UA 策略'), policy?.ua_strategy_mode);
  addChannelInfoRow(policyRows, t('已选 UA'), userAgent, {
    isCode: true,
  });
  addChannelInfoRow(policyRows, t('应用请求头'), headerKeys.join(', '), {
    isCode: true,
  });
  if (detail.response_time) {
    addChannelInfoRow(
      dispatchRows,
      t('响应时间'),
      `${detail.response_time} ms`,
    );
  }
  addChannelInfoRow(dispatchRows, t('优先级'), detail.priority);
  addChannelInfoRow(dispatchRows, t('权重'), detail.weight);
  if (detail.auto_ban !== undefined && detail.auto_ban !== null) {
    addChannelInfoRow(
      dispatchRows,
      t('自动禁用'),
      detail.auto_ban ? t('是') : t('否'),
    );
  }
  addChannelInfoRow(dispatchRows, t('密钥'), multiKeyText);
  addChannelInfoRow(dispatchRows, t('Key'), selectedKeyText);

  const sections = [
    { key: 'basic', title: t('基础'), rows: basicRows },
    { key: 'route', title: t('路由'), rows: routeRows },
    { key: 'policy', title: t('策略'), rows: policyRows },
    { key: 'dispatch', title: t('调度'), rows: dispatchRows },
  ].filter((section) => section.rows.length);

  if (!sections.length) {
    return channelName;
  }

  return (
    <div className='usage-log-channel-tooltip'>
      <div className='usage-log-channel-tooltip-header'>
        <span className='usage-log-header-audit-label-tag usage-log-channel-tooltip-label-tag-channel'>
          {t('渠道信息')}
        </span>
        <Typography.Text
          strong
          className='usage-log-channel-tooltip-name'
          title={channelName}
        >
          {channelName}
        </Typography.Text>
      </div>
      <div className='usage-log-channel-tooltip-sections'>
        {sections.map(renderChannelInfoSection)}
      </div>
      {options?.affinity ? (
        <div className='usage-log-channel-tooltip-affinity'>
          {buildChannelAffinityTooltip(options.affinity, t)}
        </div>
      ) : null}
    </div>
  );
}

// Render functions
function renderType(type, t) {
  switch (type) {
    case 1:
      return (
        <Tag color='cyan' shape='circle'>
          {t('充值')}
        </Tag>
      );
    case 2:
      return (
        <Tag color='lime' shape='circle'>
          {t('消费')}
        </Tag>
      );
    case 3:
      return (
        <Tag color='orange' shape='circle'>
          {t('管理')}
        </Tag>
      );
    case 4:
      return (
        <Tag color='purple' shape='circle'>
          {t('系统')}
        </Tag>
      );
    case 5:
      return (
        <Tag color='red' shape='circle'>
          {t('错误')}
        </Tag>
      );
    case 6:
      return (
        <Tag color='teal' shape='circle'>
          {t('退款')}
        </Tag>
      );
    default:
      return (
        <Tag color='grey' shape='circle'>
          {t('未知')}
        </Tag>
      );
  }
}

function buildStreamStatusTooltip(ss, t) {
  if (!ss) return null;
  const isCanceled =
    ss.status === 'canceled' || (!ss.status && ss.end_reason === 'client_gone');
  const statusLabel = getStreamStatusLabel(ss, t);
  const reasonLabel = isCanceled
    ? t('客户端已断开')
    : ss.end_reason || 'unknown';
  const lines = [t('流状态：{{value}}', { value: statusLabel }), reasonLabel];
  if (ss.error_count > 0) {
    lines.push(`${t('软错误')}: ${ss.error_count}`);
  }
  const normalizedEndError = String(ss.end_error || '')
    .trim()
    .toLowerCase();
  const shouldShowEndError =
    ss.end_error &&
    (!isCanceled ||
      (normalizedEndError !== 'context canceled' &&
        normalizedEndError !== 'context cancelled'));
  if (shouldShowEndError) {
    lines.push(ss.end_error);
  }
  return (
    <div style={{ lineHeight: 1.6, display: 'flex', flexDirection: 'column' }}>
      {lines.map((line, i) => (
        <div key={i}>{line}</div>
      ))}
    </div>
  );
}

function formatDurationFromMs(milliseconds) {
  return `${(Number(milliseconds) / 1000).toFixed(3).replace(/\.?0+$/, '')}s`;
}

function getStreamStatusLabel(ss, t) {
  if (ss?.status === 'ok') {
    return t('正常');
  }
  if (ss?.status === 'partial') {
    return t('部分完成');
  }
  if (
    ss?.status === 'canceled' ||
    (!ss?.status && ss?.end_reason === 'client_gone')
  ) {
    return t('已取消');
  }
  return t('异常');
}

function appendStreamStatusRows(rows, ss, t) {
  if (!ss) {
    return;
  }

  rows.push({
    key: 'stream_status',
    label: t('流状态'),
    value: getStreamStatusLabel(ss, t),
    className: 'usage-log-info-popover-value-fallback',
  });
  if (ss.end_reason) {
    rows.push({
      key: 'stream_reason',
      label: t('结束原因'),
      value: ss.end_reason,
    });
  }
  if ((ss.error_count ?? 0) > 0) {
    rows.push({
      key: 'stream_errors',
      label: t('软错误'),
      value: String(ss.error_count),
      className: 'usage-log-info-popover-value-setting',
    });
  }
}

function buildStreamTagTooltip(other, isStream, isAdminUser, t) {
  const rows = [
    {
      key: 'mode',
      label: t('状态'),
      value: isStream ? t('流') : t('非流'),
      className: 'usage-log-info-popover-value-mode',
    },
  ];

  if (other?.request_path) {
    rows.push({
      key: 'path',
      label: t('客户端路径'),
      value: other.request_path,
      className: 'usage-log-info-popover-value-path is-code',
    });
  }

  if (isAdminUser && other?.upstream_request_path) {
    rows.push({
      key: 'upstream_path',
      label: t('上游路径'),
      value: other.upstream_request_path,
      className: 'usage-log-info-popover-value-path is-code',
    });
  }

  if (isStream && other?.frt != null && Number.isFinite(Number(other.frt))) {
    rows.push({
      key: 'frt',
      label: t('首字节时间'),
      value: formatDurationFromMs(other.frt),
      className: 'usage-log-info-popover-value-setting',
    });
  }

  if (isStream) {
    appendStreamStatusRows(rows, other?.stream_status, t);
  }

  return renderUsageLogInfoPopover(t('请求信息'), rows, {
    rootClassName: 'usage-log-info-popover usage-log-stream-popover',
    tagClassName:
      'usage-log-info-popover-label-tag usage-log-stream-popover-label-tag',
  });
}

function renderIsStream(bool, t, streamStatus, other, isAdminUser) {
  const indicatorKind = !streamStatus
    ? 'ok'
    : streamStatus.status === 'partial'
      ? 'partial'
      : streamStatus.status === 'canceled' ||
          (!streamStatus.status && streamStatus.end_reason === 'client_gone')
        ? 'canceled'
        : streamStatus.status !== 'ok'
          ? 'error'
          : 'ok';
  const shouldShowIndicator = indicatorKind !== 'ok';
  const indicatorColor =
    indicatorKind === 'error'
      ? '#ef4444'
      : indicatorKind === 'canceled'
        ? '#94a3b8'
        : '#f59e0b';

  if (bool) {
    return (
      <span style={{ position: 'relative', display: 'inline-block' }}>
        <Tooltip
          className='usage-log-info-popover-layer'
          content={buildStreamTagTooltip(other, true, isAdminUser, t)}
          position='top'
          showArrow
        >
          <span>
            <Tag color='blue' shape='circle'>
              {t('流')}
            </Tag>
          </span>
        </Tooltip>
        {shouldShowIndicator && (
          <Tooltip content={buildStreamStatusTooltip(streamStatus, t)}>
            <span
              style={{
                position: 'absolute',
                right: -4,
                top: -4,
                lineHeight: 1,
                color: indicatorColor,
                cursor: 'pointer',
                userSelect: 'none',
              }}
            >
              <CircleAlert size={14} strokeWidth={2.5} color='currentColor' />
            </span>
          </Tooltip>
        )}
      </span>
    );
  } else {
    return (
      <Tooltip
        className='usage-log-info-popover-layer'
        content={buildStreamTagTooltip(other, false, isAdminUser, t)}
        position='top'
        showArrow
      >
        <span>
          <Tag color='purple' shape='circle'>
            {t('非流')}
          </Tag>
        </span>
      </Tooltip>
    );
  }
}

function renderUseTime(type, t) {
  const time = parseInt(type, 10);
  if (Number.isNaN(time) || time < 0) {
    return null;
  }
  if (time < 101) {
    return (
      <Tag color='green' shape='circle'>
        {' '}
        {time} s{' '}
      </Tag>
    );
  } else if (time < 300) {
    return (
      <Tag color='orange' shape='circle'>
        {' '}
        {time} s{' '}
      </Tag>
    );
  } else {
    return (
      <Tag color='red' shape='circle'>
        {' '}
        {time} s{' '}
      </Tag>
    );
  }
}

function renderFirstUseTime(type, t) {
  const rawTime = parseFloat(type);
  if (!Number.isFinite(rawTime) || rawTime < 0) {
    return null;
  }
  const seconds = rawTime / 1000.0;
  const time = seconds.toFixed(1);
  if (seconds < 3) {
    return (
      <Tag color='green' shape='circle'>
        {' '}
        {time} s{' '}
      </Tag>
    );
  } else if (seconds < 10) {
    return (
      <Tag color='orange' shape='circle'>
        {' '}
        {time} s{' '}
      </Tag>
    );
  } else {
    return (
      <Tag color='red' shape='circle'>
        {' '}
        {time} s{' '}
      </Tag>
    );
  }
}

function renderBillingTag(record, t) {
  const other = getLogOther(record.other);
  if (other?.billing_source === 'subscription') {
    return (
      <Tag color='green' shape='circle'>
        {t('订阅抵扣')}
      </Tag>
    );
  }
  return null;
}

function renderModelName(record, copyText, t) {
  let other = getLogOther(record.other);
  let modelMapped =
    other?.is_model_mapped &&
    other?.upstream_model_name &&
    other?.upstream_model_name !== '';
  if (!modelMapped) {
    return renderModelTag(record.model_name, {
      onClick: (event) => {
        copyText(event, record.model_name).then((r) => {});
      },
    });
  } else {
    return (
      <>
        <Space vertical align={'start'}>
          <Popover
            content={
              <div style={{ padding: 10 }}>
                <Space vertical align={'start'}>
                  <div className='flex items-center'>
                    <Typography.Text strong style={{ marginRight: 8 }}>
                      {t('请求并计费模型')}:
                    </Typography.Text>
                    {renderModelTag(record.model_name, {
                      onClick: (event) => {
                        copyText(event, record.model_name).then((r) => {});
                      },
                    })}
                  </div>
                  <div className='flex items-center'>
                    <Typography.Text strong style={{ marginRight: 8 }}>
                      {t('实际模型')}:
                    </Typography.Text>
                    {renderModelTag(other.upstream_model_name, {
                      onClick: (event) => {
                        copyText(event, other.upstream_model_name).then(
                          (r) => {},
                        );
                      },
                    })}
                  </div>
                </Space>
              </div>
            }
          >
            {renderModelTag(record.model_name, {
              onClick: (event) => {
                copyText(event, record.model_name).then((r) => {});
              },
              suffixIcon: (
                <Route
                  style={{ width: '0.9em', height: '0.9em', opacity: 0.75 }}
                />
              ),
            })}
          </Popover>
        </Space>
      </>
    );
  }
}

function toTokenNumber(value) {
  const parsed = Number(value);
  if (!Number.isFinite(parsed) || parsed <= 0) {
    return 0;
  }
  return parsed;
}

function formatTokenCount(value) {
  return toTokenNumber(value).toLocaleString();
}

function normalizeDetailText(detail) {
  return String(detail || '')
    .replace(/\n\r/g, '\n')
    .replace(/\r\n/g, '\n');
}

function getUsageLogGroupSummary(groupRatio, userGroupRatio, t) {
  const parsedUserGroupRatio = Number(userGroupRatio);
  const useUserGroupRatio =
    Number.isFinite(parsedUserGroupRatio) && parsedUserGroupRatio !== -1;
  const ratio = useUserGroupRatio ? userGroupRatio : groupRatio;
  if (ratio === undefined || ratio === null || ratio === '') {
    return '';
  }
  return `${useUserGroupRatio ? t('专属倍率') : t('分组')} ${formatRatio(ratio)}x`;
}

function getRequestHeaderPolicy(record) {
  const other = getLogOther(record?.other);
  return normalizeRequestHeaderPolicyFromLogOther(other);
}

async function copyHeaderAuditValue(event, value, successMessage, t) {
  event.preventDefault();
  event.stopPropagation();

  if (!value) {
    return;
  }

  if (await copy(value)) {
    showSuccess(successMessage);
    return;
  }

  showError(t('无法复制到剪贴板，请手动复制'));
}

function renderRequestHeaderPolicyTooltipContent(lines, t) {
  return (
    <div className='usage-log-header-audit-tooltip'>
      {lines.map(({ key, label, value, items, copyMessage }) => (
        <div
          key={key}
          className={`usage-log-header-audit-row usage-log-header-audit-row-${key}`}
        >
          <div className='usage-log-header-audit-label-wrap'>
            <span
              className={`usage-log-header-audit-label-tag usage-log-header-audit-label-tag-${key}`}
            >
              {label}
            </span>
            {copyMessage ? (
              <Button
                className='usage-log-header-audit-copy-button'
                size='small'
                theme='borderless'
                type='tertiary'
                icon={<CopyIcon size={13} />}
                onMouseDown={(event) => event.stopPropagation()}
                onClick={(event) =>
                  copyHeaderAuditValue(event, value, copyMessage, t)
                }
              >
                {t('复制')}
              </Button>
            ) : null}
          </div>
          {Array.isArray(items) && items.length ? (
            <div className='usage-log-header-audit-header-list'>
              {items.map((item, index) => {
                const headerKey = typeof item === 'string' ? item : item.key;
                const headerValue = typeof item === 'string' ? '' : item.value;
                return (
                  <div
                    key={`${headerKey}-${index}`}
                    className='usage-log-header-audit-header-item'
                  >
                    <span className='usage-log-header-audit-header-key'>
                      {headerKey}
                    </span>
                    {headerValue ? (
                      <span className='usage-log-header-audit-header-value'>
                        {headerValue}
                      </span>
                    ) : null}
                  </div>
                );
              })}
            </div>
          ) : (
            <span
              className={`usage-log-header-audit-value usage-log-header-audit-value-${key}`}
            >
              {value}
            </span>
          )}
        </div>
      ))}
    </div>
  );
}

function renderEmptyCell() {
  return <Typography.Text type='tertiary'>-</Typography.Text>;
}

function renderRequestHeaderPolicyTooltip(policy, children, t, scope = 'all') {
  if (!policy || typeof policy !== 'object') {
    return children;
  }

  const lines = buildRequestHeaderAuditLines(policy, scope, t);

  if (!lines.length) {
    return children;
  }

  return (
    <Tooltip
      className='usage-log-header-audit-tooltip-layer'
      position='top'
      showArrow
      content={renderRequestHeaderPolicyTooltipContent(lines, t)}
    >
      <span className='usage-log-header-audit-trigger'>{children}</span>
    </Tooltip>
  );
}

function renderRequestUserAgentCell(record, t) {
  const policy = getRequestHeaderPolicy(record);
  const userAgent = getAppliedUserAgent(policy);

  if (!userAgent) {
    return renderEmptyCell();
  }

  return renderRequestHeaderPolicyTooltip(
    policy,
    <span className='usage-log-user-agent-text'>{userAgent}</span>,
    t,
    'user-agent',
  );
}

function renderRequestHeaderKeysCell(record, t) {
  const policy = getRequestHeaderPolicy(record);
  const headerKeys = getAppliedHeaderKeys(policy).filter(
    (key) => !isUserAgentHeaderKey(key),
  );

  if (!headerKeys.length) {
    return renderEmptyCell();
  }

  const primaryKey = headerKeys[0];
  const remainingCount = headerKeys.length - 1;

  return renderRequestHeaderPolicyTooltip(
    policy,
    <span
      className='usage-log-header-key-summary'
      title={headerKeys.join(', ')}
    >
      <span className='usage-log-header-key-primary'>{primaryKey}</span>
      {remainingCount > 0 ? (
        <span className='usage-log-header-key-count'>+{remainingCount}</span>
      ) : null}
    </span>,
    t,
    'headers',
  );
}

function renderCompactDetailSummary(summarySegments) {
  const segments = Array.isArray(summarySegments)
    ? summarySegments.filter((segment) => segment?.text)
    : [];
  if (!segments.length) {
    return null;
  }

  return (
    <div
      style={{
        width: '100%',
        maxWidth: 240,
        lineHeight: 1.35,
      }}
    >
      {segments.map((segment, index) => (
        <Typography.Text
          key={`${segment.text}-${index}`}
          type={segment.tone === 'secondary' ? 'tertiary' : undefined}
          size={segment.tone === 'secondary' ? 'small' : undefined}
          style={{
            display: 'block',
            maxWidth: '100%',
            fontSize: 12,
            marginTop: index === 0 ? 0 : 2,
            whiteSpace: 'normal',
            overflowWrap: 'anywhere',
            wordBreak: 'break-word',
          }}
        >
          {segment.text}
        </Typography.Text>
      ))}
    </div>
  );
}

function renderUsageLogInfoPopover(title, rows, options = {}) {
  if (!Array.isArray(rows) || rows.length === 0) {
    return null;
  }

  const rootClassName = options.rootClassName || 'usage-log-info-popover';
  const tagClassName =
    options.tagClassName || 'usage-log-info-popover-label-tag';

  return (
    <div className={rootClassName}>
      <div className='usage-log-info-popover-header'>
        <span className={`usage-log-header-audit-label-tag ${tagClassName}`}>
          {title}
        </span>
      </div>
      <div className='usage-log-info-popover-row-grid'>
        {rows.map(({ key, label, value, className }) => (
          <div key={key || label} className='usage-log-info-popover-row'>
            <span className='usage-log-info-popover-label'>{label}</span>
            <span
              className={['usage-log-info-popover-value', className]
                .filter(Boolean)
                .join(' ')}
            >
              {value}
            </span>
          </div>
        ))}
      </div>
    </div>
  );
}

function getResponsesCompactModeLabel(mode, t) {
  switch (mode) {
    case 'native':
      return t('Compact 原生');
    case 'synthetic_summary':
      return t('Compact 模拟摘要');
    default:
      return mode ? String(mode) : '';
  }
}

function getResponsesCompactBadgeLabel(mode, t) {
  switch (mode) {
    case 'native':
      return t('Compact 原生标签');
    case 'synthetic_summary':
      return t('Compact 模拟标签');
    default:
      return t('Responses Compact 标签');
  }
}

function getResponsesCompactTagColor(mode) {
  switch (mode) {
    case 'native':
      return 'teal';
    case 'synthetic_summary':
      return 'violet';
    default:
      return 'grey';
  }
}

function buildResponsesCompactTooltipRows(other, isAdminUser, t) {
  const mode = other?.responses_compact_mode;
  const rows = [];

  if (mode) {
    rows.push({
      key: 'mode',
      label: t('模式'),
      value: getResponsesCompactModeLabel(mode, t),
      className: 'usage-log-info-popover-value-mode',
    });
  }
  if (!isAdminUser) {
    return rows;
  }
  if (other?.responses_compact_setting) {
    rows.push({
      key: 'setting',
      label: t('配置'),
      value: other.responses_compact_setting,
      className: 'usage-log-info-popover-value-setting',
    });
  }
  if (other?.responses_compact_upstream_path) {
    rows.push({
      key: 'path',
      label: t('上游路径'),
      value: other.responses_compact_upstream_path,
      className: 'usage-log-info-popover-value-path is-code',
    });
  }
  if (other?.responses_compact_auto_fallback === true) {
    rows.push({
      key: 'fallback',
      label: t('自动回退'),
      value: t('是'),
      className: 'usage-log-info-popover-value-fallback',
    });
  }
  if (other?.responses_encrypted_context_retry === true) {
    rows.push({
      key: 'encrypted_context_retry',
      label: t('加密上下文重试'),
      value: t('是'),
      className: 'usage-log-info-popover-value-encrypted-retry',
    });
  }
  if (other?.responses_remote_compact_first_data_timeout === true) {
    rows.push({
      key: 'remote_compaction_first_data_timeout',
      label: t('远程压缩首个事件超时'),
      value: t('是'),
      className: 'usage-log-info-popover-value-remote-compact-timeout',
    });
  }
  const capability = other?.channel_capability_snapshot;
  if (capability?.source) {
    rows.push({
      key: 'capability_source',
      label: t('能力来源'),
      value: capability.source,
      className: 'usage-log-info-popover-value-capability-source is-code',
    });
  }
  if (capability?.profile) {
    rows.push({
      key: 'upstream_profile',
      label: t('上游配置'),
      value: capability.profile,
      className: 'usage-log-info-popover-value-upstream-profile is-code',
    });
  }
  if (capability?.compact_mode_effective) {
    rows.push({
      key: 'effective_compact_mode',
      label: t('生效 Compact 模式'),
      value: capability.compact_mode_effective,
      className: 'usage-log-info-popover-value-effective-mode is-code',
    });
  }
  if (typeof capability?.supports_stream_options_include_usage === 'boolean') {
    rows.push({
      key: 'stream_usage_option',
      label: t('流用量能力'),
      value: capability.supports_stream_options_include_usage
        ? t('支持')
        : t('不支持'),
      className: 'usage-log-info-popover-value-capability-source',
    });
  }

  return rows;
}

function buildResponsesCompactTooltip(other, isAdminUser, t) {
  const rows = buildResponsesCompactTooltipRows(other, isAdminUser, t);

  const title = other?.responses_compact_mode
    ? t('Responses Compact')
    : t('Responses');

  return renderUsageLogInfoPopover(title, rows, {
    tagClassName: 'usage-log-compact-popover-label-tag',
  });
}

function renderResponsesCompactTag(other, isAdminUser, t) {
  const mode = other?.responses_compact_mode;
  if (!shouldRenderResponsesCompactTag(other)) {
    return null;
  }

  const compactTag = mode ? (
    <Tooltip
      className='usage-log-info-popover-layer'
      content={buildResponsesCompactTooltip(other, isAdminUser, t)}
      position='top'
      showArrow
    >
      <span>
        <Tag color={getResponsesCompactTagColor(mode)} shape='circle'>
          {getResponsesCompactBadgeLabel(mode, t)}
        </Tag>
      </span>
    </Tooltip>
  ) : null;

  return compactTag;
}

function getUsageLogDetailSummary(record, text, billingDisplayMode, t) {
  const other = getLogOther(record.other);

  if (record.type === 6) {
    return {
      segments: [{ text: t('异步任务退款'), tone: 'primary' }],
    };
  }

  if (other == null || record.type !== 2) {
    return null;
  }

  if (
    other?.violation_fee === true ||
    Boolean(other?.violation_fee_code) ||
    Boolean(other?.violation_fee_marker)
  ) {
    const feeQuota = other?.fee_quota ?? record?.quota;
    const groupText = getUsageLogGroupSummary(
      other?.group_ratio,
      other?.user_group_ratio,
      t,
    );
    return {
      segments: [
        groupText ? { text: groupText, tone: 'primary' } : null,
        { text: t('违规扣费'), tone: 'primary' },
        {
          text: t('扣费：{{value}}', { value: renderQuota(feeQuota, 6) }),
          tone: 'secondary',
        },
        text
          ? { text: t('详情：{{value}}', { value: text }), tone: 'secondary' }
          : null,
      ].filter(Boolean),
    };
  }

  const summaryOpts = {
    ...other,
    displayMode: billingDisplayMode,
    outputMode: 'segments',
  };

  if (other?.billing_mode === 'tiered_expr') {
    return {
      segments: renderTieredModelPriceSimple(summaryOpts),
    };
  }

  return {
    segments: other?.claude
      ? renderModelPriceSimple({ ...summaryOpts, provider: 'claude' })
      : renderModelPriceSimple({ ...summaryOpts, provider: 'openai' }),
  };
}

export const getLogsColumns = ({
  t,
  COLUMN_KEYS,
  copyText,
  openEditUserPanel,
  openChannelAffinityUsageCacheModal,
  isAdminUser,
  billingDisplayMode = 'price',
}) => {
  return [
    {
      key: COLUMN_KEYS.TIME,
      title: t('时间'),
      dataIndex: 'timestamp2string',
    },
    {
      key: COLUMN_KEYS.CHANNEL,
      title: t('渠道'),
      dataIndex: 'channel',
      render: (text, record, index) => {
        let isMultiKey = false;
        let multiKeyIndex = -1;
        let content = t('渠道：{{value}}', { value: record.channel });
        let routeText = String(record.channel || '');
        let affinity = null;
        let showMarker = false;
        let other = getLogOther(record.other);
        if (other?.admin_info) {
          let adminInfo = other.admin_info;
          if (adminInfo?.is_multi_key) {
            isMultiKey = true;
            multiKeyIndex = adminInfo.multi_key_index;
          }
          if (
            Array.isArray(adminInfo.use_channel) &&
            adminInfo.use_channel.length > 0
          ) {
            routeText = adminInfo.use_channel.join(' -> ');
            content = t('渠道：{{value}}', { value: routeText });
          }
          if (adminInfo.channel_affinity) {
            affinity = adminInfo.channel_affinity;
            showMarker = true;
          }
        }

        if (record.type === 3) {
          const auditChannelId =
            other?.admin_info?.channel_status_audit?.channel_id;
          if (!auditChannelId) {
            return null;
          }
          return (
            <Tag
              color={colors[parseInt(auditChannelId) % colors.length] || 'grey'}
              shape='circle'
            >
              {auditChannelId}
            </Tag>
          );
        }

        return isAdminUser &&
          (record.type === 0 ||
            record.type === 2 ||
            record.type === 5 ||
            record.type === 6) ? (
          <Space>
            <span style={{ position: 'relative', display: 'inline-block' }}>
              <Tooltip
                className='usage-log-channel-tooltip-popover'
                content={renderChannelInfoTooltip(
                  record,
                  {
                    routeText,
                    isMultiKey,
                    multiKeyIndex,
                    affinity,
                  },
                  t,
                )}
                position='top'
                showArrow
              >
                <span>
                  <Tag
                    color={colors[parseInt(text) % colors.length]}
                    shape='circle'
                  >
                    {text}
                  </Tag>
                </span>
              </Tooltip>
              {showMarker && (
                <Tooltip
                  content={
                    <div style={{ lineHeight: 1.6 }}>
                      <div>{content}</div>
                      {affinity ? (
                        <div style={{ marginTop: 6 }}>
                          {buildChannelAffinityTooltip(affinity, t)}
                        </div>
                      ) : null}
                    </div>
                  }
                >
                  <span
                    style={{
                      position: 'absolute',
                      right: -4,
                      top: -4,
                      lineHeight: 1,
                      fontWeight: 600,
                      color: '#f59e0b',
                      cursor: 'pointer',
                      userSelect: 'none',
                    }}
                    onClick={(e) => {
                      e.stopPropagation();
                      openChannelAffinityUsageCacheModal?.(affinity);
                    }}
                  >
                    <Sparkles
                      size={14}
                      strokeWidth={2}
                      color='currentColor'
                      fill='currentColor'
                    />
                  </span>
                </Tooltip>
              )}
            </span>
            {isMultiKey && (
              <Tag color='white' shape='circle'>
                {multiKeyIndex}
              </Tag>
            )}
          </Space>
        ) : null;
      },
    },
    {
      key: COLUMN_KEYS.USERNAME,
      title: t('用户'),
      dataIndex: 'username',
      render: (text, record) => {
        if (!isAdminUser) {
          return <></>;
        }
        const other = getLogOther(record.other);
        const isManageLog = record.type === 3;
        const manageActor = isManageLog
          ? other?.admin_info?.admin_username || t('系统')
          : '';
        const displayText = isManageLog
          ? manageActor
          : String(text || record.user_id || '?');
        const canOpen = Boolean(record.user_id) && !isManageLog;
        const handleOpen = (event) => {
          if (!canOpen) {
            return;
          }
          event.stopPropagation();
          openEditUserPanel(record.user_id);
        };
        return (
          <Space spacing={4}>
            <Avatar
              size='extra-small'
              color={stringToColor(displayText)}
              style={{ cursor: canOpen ? 'pointer' : 'default' }}
              onClick={canOpen ? handleOpen : undefined}
            >
              {displayText.slice(0, 1)}
            </Avatar>
            <Typography.Text
              link={canOpen}
              style={{ cursor: canOpen ? 'pointer' : 'default' }}
              onClick={canOpen ? handleOpen : undefined}
            >
              {displayText}
            </Typography.Text>
          </Space>
        );
      },
    },
    {
      key: COLUMN_KEYS.TOKEN,
      title: t('令牌'),
      dataIndex: 'token_name',
      render: (text, record, index) => {
        return record.type === 0 ||
          record.type === 2 ||
          record.type === 5 ||
          record.type === 6 ? (
          <div>
            <Tag
              color='grey'
              shape='circle'
              onClick={(event) => {
                copyText(event, text);
              }}
            >
              {' '}
              {t(text)}{' '}
            </Tag>
          </div>
        ) : (
          <></>
        );
      },
    },
    {
      key: COLUMN_KEYS.GROUP,
      title: t('分组'),
      dataIndex: 'group',
      render: (text, record, index) => {
        if (
          record.type === 0 ||
          record.type === 2 ||
          record.type === 5 ||
          record.type === 6
        ) {
          if (record.group) {
            return <>{renderGroup(record.group)}</>;
          } else {
            let other = null;
            try {
              other = JSON.parse(record.other);
            } catch (e) {
              console.error(
                `Failed to parse record.other: "${record.other}".`,
                e,
              );
            }
            if (other === null) {
              return <></>;
            }
            if (other.group !== undefined) {
              return <>{renderGroup(other.group)}</>;
            } else {
              return <></>;
            }
          }
        } else {
          return <></>;
        }
      },
    },
    {
      key: COLUMN_KEYS.TYPE,
      title: t('类型'),
      dataIndex: 'type',
      render: (text, record, index) => {
        return <>{renderType(text, t)}</>;
      },
    },
    {
      key: COLUMN_KEYS.MODEL,
      title: t('模型'),
      dataIndex: 'model_name',
      render: (text, record, index) => {
        return record.type === 0 ||
          record.type === 2 ||
          record.type === 5 ||
          record.type === 6 ? (
          <>{renderModelName(record, copyText, t)}</>
        ) : (
          <></>
        );
      },
    },
    {
      key: COLUMN_KEYS.USE_TIME,
      title: t('用时/首字'),
      dataIndex: 'use_time',
      render: (text, record, index) => {
        if (!(record.type === 2 || record.type === 5)) {
          return <></>;
        }
        if (record.is_stream) {
          let other = getLogOther(record.other);
          return (
            <>
              <Space>
                {renderUseTime(text, t)}
                {renderFirstUseTime(other?.frt, t)}
                {renderIsStream(
                  record.is_stream,
                  t,
                  other?.stream_status,
                  other,
                  isAdminUser,
                )}
                {renderResponsesCompactTag(other, isAdminUser, t)}
              </Space>
            </>
          );
        } else {
          let other = getLogOther(record.other);
          return (
            <>
              <Space>
                {renderUseTime(text, t)}
                {renderIsStream(record.is_stream, t, null, other, isAdminUser)}
                {renderResponsesCompactTag(other, isAdminUser, t)}
              </Space>
            </>
          );
        }
      },
    },
    ...(shouldIncludeResponsesRoutingColumn(isAdminUser)
      ? [
          {
            key: COLUMN_KEYS.ROUTING_RESULT,
            title: t('Responses 路由'),
            dataIndex: 'other',
            width: 180,
            render: (text, record) => {
              if (!(record.type === 2 || record.type === 5)) {
                return <></>;
              }
              return (
                <ResponsesRoutingResult
                  other={getLogOther(record.other)}
                  t={t}
                />
              );
            },
          },
        ]
      : []),
    ...(shouldIncludeChannelHealthRoutingColumn(isAdminUser)
      ? [
          {
            key: COLUMN_KEYS.CHANNEL_HEALTH,
            title: t('渠道健康'),
            dataIndex: 'other',
            width: 180,
            render: (text, record) => {
              if (!(record.type === 2 || record.type === 5)) {
                return <></>;
              }
              return (
                <ChannelHealthRoutingResult
                  other={getLogOther(record.other)}
                  t={t}
                />
              );
            },
          },
        ]
      : []),
    {
      key: COLUMN_KEYS.PROMPT,
      title: (
        <div className='flex items-center gap-1'>
          {t('输入')}
          <Tooltip
            content={t(
              '根据 Anthropic 协定，/v1/messages 的输入 tokens 仅统计非缓存输入，不包含缓存读取与缓存写入 tokens。',
            )}
          >
            <IconHelpCircle className='text-gray-400 cursor-help' />
          </Tooltip>
        </div>
      ),
      dataIndex: 'prompt_tokens',
      render: (text, record, index) => {
        const other = getLogOther(record.other);
        const cacheSummary = getLogPromptCacheStats(text, other);
        const hasCacheRead = cacheSummary.cacheReadTokens > 0;
        const hasCacheWrite = cacheSummary.cacheWriteTokens > 0;
        let cacheText = '';
        if (hasCacheRead && hasCacheWrite) {
          cacheText = `${t('缓存读')} ${formatTokenCount(cacheSummary.cacheReadTokens)} · ${t('写')} ${formatTokenCount(cacheSummary.cacheWriteTokens)}`;
        } else if (hasCacheRead) {
          cacheText = `${t('缓存读')} ${formatTokenCount(cacheSummary.cacheReadTokens)}`;
        } else if (hasCacheWrite) {
          cacheText = `${t('缓存写')} ${formatTokenCount(cacheSummary.cacheWriteTokens)}`;
        }

        const hasInputStats =
          Number(text) > 0 ||
          Number(record.completion_tokens) > 0 ||
          hasCacheRead ||
          hasCacheWrite;

        return record.type === 0 ||
          record.type === 2 ||
          record.type === 5 ||
          record.type === 6 ? (
          <div
            style={{
              display: 'inline-flex',
              flexDirection: 'column',
              alignItems: 'flex-start',
              lineHeight: 1.2,
            }}
          >
            <span>{text}</span>
            {cacheText ? (
              <span
                style={{
                  marginTop: 2,
                  fontSize: 11,
                  color: 'var(--semi-color-text-2)',
                  whiteSpace: 'nowrap',
                }}
              >
                {cacheText}
              </span>
            ) : null}
            {hasInputStats && cacheSummary.cacheRate !== null ? (
              <span
                style={{
                  marginTop: 2,
                  fontSize: 11,
                  color: 'var(--semi-color-text-2)',
                  whiteSpace: 'nowrap',
                }}
              >
                {t('命中率')} {(cacheSummary.cacheRate * 100).toFixed(2)}%
              </span>
            ) : null}
          </div>
        ) : (
          <></>
        );
      },
    },
    {
      key: COLUMN_KEYS.COMPLETION,
      title: t('输出'),
      dataIndex: 'completion_tokens',
      render: (text, record, index) => {
        return parseInt(text) > 0 &&
          (record.type === 0 ||
            record.type === 2 ||
            record.type === 5 ||
            record.type === 6) ? (
          <>{<span> {text} </span>}</>
        ) : (
          <></>
        );
      },
    },
    {
      key: COLUMN_KEYS.COST,
      title: t('花费'),
      dataIndex: 'quota',
      render: (text, record, index) => {
        if (!(
          record.type === 0 ||
          record.type === 2 ||
          record.type === 5 ||
          record.type === 6
        )) {
          return <></>;
        }
        const other = getLogOther(record.other);
        const isSubscription = other?.billing_source === 'subscription';
        if (isSubscription) {
          // Subscription billed: show only tag (no $0), but keep tooltip for equivalent cost.
          return (
            <Tooltip
              content={t('由订阅抵扣：{{value}}', {
                value: renderQuota(text, 6),
              })}
            >
              <span>{renderBillingTag(record, t)}</span>
            </Tooltip>
          );
        }
        return <>{renderQuota(text, 6)}</>;
      },
    },
    {
      key: COLUMN_KEYS.REQUEST_UA,
      title: t('已选 UA'),
      dataIndex: 'other',
      width: 160,
      render: (text, record) => {
        if (!(isAdminUser && (record.type === 2 || record.type === 5))) {
          return <></>;
        }
        return renderRequestUserAgentCell(record, t);
      },
    },
    {
      key: COLUMN_KEYS.REQUEST_HEADERS,
      title: t('应用请求头'),
      dataIndex: 'other',
      width: 150,
      render: (text, record) => {
        if (!(isAdminUser && (record.type === 2 || record.type === 5))) {
          return <></>;
        }
        return renderRequestHeaderKeysCell(record, t);
      },
    },
    {
      key: COLUMN_KEYS.IP,
      title: (
        <div className='flex items-center gap-1'>
          {t('IP')}
          <Tooltip
            content={t(
              '只有当用户设置开启IP记录时，才会进行请求和错误类型日志的IP记录',
            )}
          >
            <IconHelpCircle className='text-gray-400 cursor-help' />
          </Tooltip>
        </div>
      ),
      dataIndex: 'ip',
      render: (text, record, index) => {
        const showIp = shouldShowLogIp({
          isAdminUser,
          recordType: record.type,
          ip: text,
        });
        return showIp ? (
          <Tooltip content={text}>
            <span>
              <Tag
                color='orange'
                shape='circle'
                onClick={(event) => {
                  copyText(event, text);
                }}
              >
                {text}
              </Tag>
            </span>
          </Tooltip>
        ) : (
          <></>
        );
      },
    },
    {
      key: COLUMN_KEYS.RETRY,
      title: t('重试'),
      dataIndex: 'retry',
      render: (text, record, index) => {
        if (!(record.type === 2 || record.type === 5)) {
          return <></>;
        }
        let content = t('渠道：{{value}}', { value: record.channel });
        if (record.other !== '') {
          let other = JSON.parse(record.other);
          if (other === null) {
            return <></>;
          }
          if (other.admin_info !== undefined) {
            if (
              other.admin_info.use_channel !== null &&
              other.admin_info.use_channel !== undefined &&
              other.admin_info.use_channel !== ''
            ) {
              let useChannel = other.admin_info.use_channel;
              let useChannelStr = useChannel.join('->');
              content = t('渠道：{{value}}', { value: useChannelStr });
            }
          }
        }
        return isAdminUser ? <div>{content}</div> : <></>;
      },
    },
    {
      key: COLUMN_KEYS.DETAILS,
      title: t('详情'),
      dataIndex: 'content',
      fixed: 'right',
      width: 240,
      render: (text, record, index) => {
        const detailSummary = getUsageLogDetailSummary(
          record,
          text,
          billingDisplayMode,
          t,
        );

        if (!detailSummary) {
          const detailContent = text || '-';

          return (
            <Tooltip content={detailContent} position='top' trigger='hover'>
              <div
                tabIndex={0}
                className='line-clamp-2 break-words'
                style={{ maxWidth: 240, marginBottom: 0 }}
              >
                {detailContent}
              </div>
            </Tooltip>
          );
        }

        return renderCompactDetailSummary(detailSummary.segments);
      },
    },
  ];
};
