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

import React, { useContext, useEffect, useRef, useState } from 'react';
import {
  Button,
  Col,
  Form,
  Row,
  Spin,
  DatePicker,
  Typography,
  Modal,
} from '@douyinfe/semi-ui';
import dayjs from 'dayjs';
import { useTranslation } from 'react-i18next';
import {
  compareObjects,
  API,
  showError,
  showSuccess,
  showWarning,
} from '../../../helpers';
import { StatusContext } from '../../../context/Status';
import useRepeatingDomPatch from '../../../hooks/common/useRepeatingDomPatch';

const { Text } = Typography;

const RETENTION_DEFAULTS = {
  'log_retention_setting.enabled': false,
  'log_retention_setting.run_interval_hours': 24,
  'log_retention_setting.batch_size': 500,
  'log_retention_setting.max_batches': 200,
  'log_retention_setting.consume_retention_days': 0,
  'log_retention_setting.error_retention_days': 0,
  'log_retention_setting.system_retention_days': 0,
  'log_retention_setting.manage_retention_days': 0,
  'log_retention_setting.topup_retention_days': 0,
  'log_retention_setting.refund_retention_days': 0,
  'log_retention_setting.unknown_retention_days': 0,
  'log_retention_setting.request_payload_retention_days': 0,
  'log_retention_setting.response_payload_retention_days': 0,
  'log_retention_setting.server_log_cleanup_enabled': false,
  'log_retention_setting.server_log_keep_files': 30,
  'log_retention_setting.server_log_keep_days': 30,
  'log_retention_setting.server_log_max_total_size_mb': 0,
};

const RETENTION_BOOL_FIELDS = new Set([
  'enabled',
  'server_log_cleanup_enabled',
]);

const RETENTION_DAY_FIELDS = [
  ['log_retention_setting.consume_retention_days', '消费日志保留天数'],
  ['log_retention_setting.error_retention_days', '错误日志保留天数'],
  ['log_retention_setting.system_retention_days', '系统日志保留天数'],
  ['log_retention_setting.manage_retention_days', '管理日志保留天数'],
  ['log_retention_setting.topup_retention_days', '充值日志保留天数'],
  ['log_retention_setting.refund_retention_days', '退款日志保留天数'],
  ['log_retention_setting.unknown_retention_days', '未知日志保留天数'],
  ['log_retention_setting.request_payload_retention_days', '请求明细保留天数'],
  ['log_retention_setting.response_payload_retention_days', '响应明细保留天数'],
];

const RETENTION_LOG_TYPE_LABELS = {
  consume: '消费日志',
  error: '错误日志',
  system: '系统日志',
  manage: '管理日志',
  topup: '充值日志',
  refund: '退款日志',
  unknown: '未知日志',
};

const RETENTION_KEYS = Object.keys(RETENTION_DEFAULTS);

export default function SettingsLog(props) {
  const { t } = useTranslation();
  const [statusState, statusDispatch] = useContext(StatusContext);
  const [loading, setLoading] = useState(false);
  const [loadingCleanHistoryLog, setLoadingCleanHistoryLog] = useState(false);
  const [retentionRunning, setRetentionRunning] = useState(false);
  const [retentionResult, setRetentionResult] = useState(null);
  const containerRef = useRef(null);
  const [inputs, setInputs] = useState({
    LogConsumeEnabled: false,
    'general_setting.log_filter_autocomplete_enabled': true,
    historyTimestamp: dayjs().subtract(1, 'month').toDate(),
    ...RETENTION_DEFAULTS,
  });
  const refForm = useRef();
  const [inputsRow, setInputsRow] = useState(inputs);

  function onSubmit() {
    const updateArray = compareObjects(inputs, inputsRow).filter(
      (item) => item.key !== 'historyTimestamp',
    );

    if (!updateArray.length) return showWarning(t('你似乎并没有修改什么'));
    const requestQueue = updateArray.map((item) => {
      return API.put('/api/option/', {
        key: item.key,
        value: String(inputs[item.key]),
      });
    });
    setLoading(true);
    Promise.all(requestQueue)
      .then((res) => {
        if (requestQueue.length === 1) {
          if (res.includes(undefined)) return;
        } else if (requestQueue.length > 1) {
          if (res.includes(undefined))
            return showError(t('部分保存失败，请重试'));
        }
        showSuccess(t('保存成功'));
        statusDispatch({
          type: 'set',
          payload: {
            ...(statusState?.status || {}),
            log_filter_autocomplete_enabled:
              inputs['general_setting.log_filter_autocomplete_enabled'],
          },
        });
        props.refresh();
      })
      .catch(() => {
        showError(t('保存失败，请重试'));
      })
      .finally(() => {
        setLoading(false);
      });
  }
  async function onCleanHistoryLog() {
    if (!inputs.historyTimestamp) {
      showError(t('请选择日志记录时间'));
      return;
    }

    const now = dayjs();
    const targetDate = dayjs(inputs.historyTimestamp);
    const targetTime = targetDate.format('YYYY-MM-DD HH:mm:ss');
    const currentTime = now.format('YYYY-MM-DD HH:mm:ss');
    const daysDiff = now.diff(targetDate, 'day');

    Modal.confirm({
      title: t('确认清除历史日志'),
      content: (
        <div style={{ lineHeight: '1.8' }}>
          <p>
            <Text>{t('当前时间：')}</Text>
            <Text strong style={{ color: '#52c41a' }}>
              {currentTime}
            </Text>
          </p>
          <p>
            <Text>{t('选择时间：')}</Text>
            <Text strong type='danger'>
              {targetTime}
            </Text>
            {daysDiff > 0 && (
              <Text type='tertiary'>
                {' '}
                ({t('约 {{count}} 天前', { count: daysDiff })})
              </Text>
            )}
          </p>
          <div
            style={{
              background: '#fff7e6',
              border: '1px solid #ffd591',
              padding: '12px',
              borderRadius: '4px',
              marginTop: '12px',
              color: '#333',
            }}
          >
            <Text strong style={{ color: '#d46b08' }}>
              {t('注意：')}
            </Text>
            <Text style={{ color: '#333' }}>{t('将删除')} </Text>
            <Text strong style={{ color: '#cf1322' }}>
              {targetTime}
            </Text>
            {daysDiff > 0 && (
              <Text style={{ color: '#8c8c8c' }}>
                {' '}
                ({t('约 {{count}} 天前', { count: daysDiff })})
              </Text>
            )}
            <Text style={{ color: '#333' }}> {t('之前的所有日志')}</Text>
          </div>
          <p style={{ marginTop: '12px' }}>
            <Text type='danger'>
              {t('此操作不可恢复，请仔细确认时间后再操作！')}
            </Text>
          </p>
        </div>
      ),
      okText: t('确认删除'),
      cancelText: t('取消'),
      okType: 'danger',
      onOk: async () => {
        try {
          setLoadingCleanHistoryLog(true);
          const res = await API.delete(
            `/api/log/?target_timestamp=${Date.parse(inputs.historyTimestamp) / 1000}`,
          );
          const { success, message, data } = res.data;
          if (success) {
            showSuccess(`${data} ${t('条日志已清理！')}`);
            return;
          } else {
            throw new Error(t('日志清理失败：') + message);
          }
        } catch (error) {
          showError(error.message);
        } finally {
          setLoadingCleanHistoryLog(false);
        }
      },
    });
  }

  const isRetentionDirty = () =>
    compareObjects(inputs, inputsRow).some((item) =>
      RETENTION_KEYS.includes(item.key),
    );

  async function runLogRetention(preview) {
    if (isRetentionDirty()) {
      showWarning(t('请先保存保留策略再执行清理'));
      return;
    }
    setRetentionRunning(true);
    try {
      const res = await API.post('/api/log/retention/execute', { preview });
      const { success, message, data } = res.data;
      if (!success) {
        throw new Error(message);
      }
      setRetentionResult(data);
      showSuccess(preview ? t('清理预览完成') : t('清理执行完成'));
    } catch (error) {
      showError(error.message);
    } finally {
      setRetentionRunning(false);
    }
  }

  function onPreviewLogRetention() {
    runLogRetention(true);
  }

  function onExecuteLogRetention() {
    if (isRetentionDirty()) {
      showWarning(t('请先保存保留策略再执行清理'));
      return;
    }
    Modal.confirm({
      title: t('确认执行日志清理'),
      content: (
        <div style={{ lineHeight: '1.8' }}>
          <p>
            {t(
              '将按当前保存的保留策略永久删除匹配的数据库日志、明细字段和运行日志文件。',
            )}
          </p>
          <p>
            <Text type='danger'>
              {t('此操作不可恢复，请先预览确认命中范围。')}
            </Text>
          </p>
        </div>
      ),
      okText: t('确认执行'),
      cancelText: t('取消'),
      okType: 'danger',
      onOk: () => runLogRetention(false),
    });
  }

  useEffect(() => {
    const currentInputs = {};
    for (let key in props.options) {
      if (Object.keys(inputs).includes(key)) {
        if (key.startsWith('log_retention_setting.')) {
          const field = key.slice('log_retention_setting.'.length);
          const raw = props.options[key];
          if (RETENTION_BOOL_FIELDS.has(field)) {
            currentInputs[key] = raw === true || raw === 'true';
          } else {
            const parsed = Number(raw);
            currentInputs[key] = Number.isFinite(parsed)
              ? parsed
              : RETENTION_DEFAULTS[key];
          }
        } else {
          currentInputs[key] = props.options[key];
        }
      }
    }
    for (const key of RETENTION_KEYS) {
      if (!(key in currentInputs)) {
        currentInputs[key] = inputs[key];
      }
    }
    currentInputs['historyTimestamp'] = inputs.historyTimestamp;
    setInputs(Object.assign(inputs, currentInputs));
    setInputsRow(structuredClone(currentInputs));
    refForm.current.setValues(currentInputs);
  }, [props.options]);

  useRepeatingDomPatch(() => {
    const patchInputs = () => {
      const container = containerRef.current;
      if (!container) return;

      const wrapper = container.querySelector('#historyTimestamp');
      if (
        wrapper &&
        wrapper.tagName.toLowerCase() !== 'input' &&
        wrapper.tagName.toLowerCase() !== 'textarea'
      ) {
        wrapper.id = 'historyTimestamp-wrapper';
      }

      const input = container.querySelector(
        '.history-timestamp-field input:not([aria-hidden="true"])',
      );
      if (input) {
        input.id = 'historyTimestamp';
        input.name = 'historyTimestamp';
      }

      container
        .querySelectorAll('textarea[aria-hidden="true"]:not([name])')
        .forEach((element, index) => {
          element.name = `operation-hidden-textarea-${index + 1}`;
        });
    };

    patchInputs();
  }, [inputs.historyTimestamp, props.options]);

  return (
    <>
      <Spin spinning={loading}>
        <div ref={containerRef}>
          <Form
            values={inputs}
            getFormApi={(formAPI) => (refForm.current = formAPI)}
            style={{ marginBottom: 15 }}
          >
            <Form.Section text={t('日志设置')}>
              <Row gutter={16}>
                <Col xs={24} sm={12} md={8} lg={8} xl={8}>
                  <Form.Switch
                    field={'LogConsumeEnabled'}
                    label={t('启用额度消费日志记录')}
                    size='default'
                    checkedText={t('开')}
                    uncheckedText={t('关')}
                    onChange={(value) => {
                      setInputs({
                        ...inputs,
                        LogConsumeEnabled: value,
                      });
                    }}
                  />
                </Col>
                <Col xs={24} sm={12} md={8} lg={8} xl={8}>
                  <Form.Switch
                    field={'general_setting.log_filter_autocomplete_enabled'}
                    label={t('启用日志筛选联想')}
                    extraText={t(
                      '控制使用日志、任务日志、绘图日志筛选输入框的联想提示',
                    )}
                    size='default'
                    checkedText={t('开')}
                    uncheckedText={t('关')}
                    onChange={(value) => {
                      setInputs({
                        ...inputs,
                        'general_setting.log_filter_autocomplete_enabled':
                          value,
                      });
                    }}
                  />
                </Col>
                <Col xs={24} sm={12} md={8} lg={8} xl={8}>
                  <Spin spinning={loadingCleanHistoryLog}>
                    <Form.DatePicker
                      label={t('清除历史日志')}
                      field={'historyTimestamp'}
                      id='historyTimestamp'
                      className='history-timestamp-field'
                      type='dateTime'
                      inputReadOnly={true}
                      onChange={(value) => {
                        setInputs({
                          ...inputs,
                          historyTimestamp: value,
                        });
                      }}
                    />
                    <Text
                      type='tertiary'
                      size='small'
                      style={{
                        display: 'block',
                        marginTop: 4,
                        marginBottom: 8,
                      }}
                    >
                      {t('将清除选定时间之前的所有日志')}
                    </Text>
                    <Button
                      size='default'
                      type='danger'
                      onClick={onCleanHistoryLog}
                    >
                      {t('清除历史日志')}
                    </Button>
                  </Spin>
                </Col>
              </Row>
            </Form.Section>

            <Form.Section text={t('日志保留策略')}>
              <Row gutter={16}>
                <Col xs={24} sm={12} md={8} lg={8} xl={8}>
                  <Form.Switch
                    field={'log_retention_setting.enabled'}
                    label={t('启用自动清理')}
                    size='default'
                    checkedText={t('开')}
                    uncheckedText={t('关')}
                    onChange={(value) => {
                      setInputs({
                        ...inputs,
                        'log_retention_setting.enabled': value,
                      });
                    }}
                  />
                </Col>
                <Col xs={24} sm={12} md={8} lg={8} xl={4}>
                  <Form.InputNumber
                    field={'log_retention_setting.run_interval_hours'}
                    label={t('执行间隔（小时）')}
                    min={1}
                    max={720}
                    precision={0}
                    style={{ width: '100%' }}
                    onChange={(value) => {
                      setInputs({
                        ...inputs,
                        'log_retention_setting.run_interval_hours': value,
                      });
                    }}
                  />
                </Col>
                <Col xs={24} sm={12} md={8} lg={8} xl={4}>
                  <Form.InputNumber
                    field={'log_retention_setting.batch_size'}
                    label={t('批大小')}
                    min={1}
                    max={5000}
                    precision={0}
                    style={{ width: '100%' }}
                    onChange={(value) => {
                      setInputs({
                        ...inputs,
                        'log_retention_setting.batch_size': value,
                      });
                    }}
                  />
                </Col>
                <Col xs={24} sm={12} md={8} lg={8} xl={4}>
                  <Form.InputNumber
                    field={'log_retention_setting.max_batches'}
                    label={t('单次最大批次')}
                    min={1}
                    max={1000}
                    precision={0}
                    style={{ width: '100%' }}
                    onChange={(value) => {
                      setInputs({
                        ...inputs,
                        'log_retention_setting.max_batches': value,
                      });
                    }}
                  />
                </Col>
              </Row>

              <Row gutter={16} style={{ marginTop: 12 }}>
                {RETENTION_DAY_FIELDS.map(([key, label]) => (
                  <Col key={key} xs={24} sm={12} md={8} lg={6} xl={6}>
                    <Form.InputNumber
                      field={key}
                      label={t(label)}
                      min={0}
                      max={3650}
                      precision={0}
                      style={{ width: '100%' }}
                      onChange={(value) => {
                        setInputs({ ...inputs, [key]: value });
                      }}
                    />
                  </Col>
                ))}
              </Row>
              <Text type='tertiary' size='small'>
                {t('天数填 0 表示不清理该类型')}
              </Text>
            </Form.Section>

            <Form.Section text={t('运行日志文件清理')}>
              <Row gutter={16}>
                <Col xs={24} sm={12} md={8} lg={8} xl={6}>
                  <Form.Switch
                    field={'log_retention_setting.server_log_cleanup_enabled'}
                    label={t('启用运行日志文件清理')}
                    size='default'
                    checkedText={t('开')}
                    uncheckedText={t('关')}
                    onChange={(value) => {
                      setInputs({
                        ...inputs,
                        'log_retention_setting.server_log_cleanup_enabled':
                          value,
                      });
                    }}
                  />
                </Col>
                <Col xs={24} sm={12} md={8} lg={8} xl={6}>
                  <Form.InputNumber
                    field={'log_retention_setting.server_log_keep_files'}
                    label={t('保留文件数')}
                    min={0}
                    max={10000}
                    precision={0}
                    style={{ width: '100%' }}
                    onChange={(value) => {
                      setInputs({
                        ...inputs,
                        'log_retention_setting.server_log_keep_files': value,
                      });
                    }}
                  />
                </Col>
                <Col xs={24} sm={12} md={8} lg={8} xl={6}>
                  <Form.InputNumber
                    field={'log_retention_setting.server_log_keep_days'}
                    label={t('保留天数')}
                    min={0}
                    max={3650}
                    precision={0}
                    style={{ width: '100%' }}
                    onChange={(value) => {
                      setInputs({
                        ...inputs,
                        'log_retention_setting.server_log_keep_days': value,
                      });
                    }}
                  />
                </Col>
                <Col xs={24} sm={12} md={8} lg={8} xl={6}>
                  <Form.InputNumber
                    field={'log_retention_setting.server_log_max_total_size_mb'}
                    label={t('最大总大小（MB）')}
                    min={0}
                    max={1048576}
                    precision={0}
                    style={{ width: '100%' }}
                    onChange={(value) => {
                      setInputs({
                        ...inputs,
                        'log_retention_setting.server_log_max_total_size_mb':
                          value,
                      });
                    }}
                  />
                </Col>
              </Row>
              <Text type='tertiary' size='small'>
                {t('设为 0 表示关闭对应的文件数或大小清理')}
              </Text>
            </Form.Section>

            <Row style={{ marginBottom: 12 }}>
              <Button size='default' onClick={onSubmit}>
                {t('保存日志设置')}
              </Button>
              <Button
                size='default'
                style={{ marginLeft: 8 }}
                loading={retentionRunning}
                onClick={onPreviewLogRetention}
              >
                {t('预览清理')}
              </Button>
              <Button
                size='default'
                type='danger'
                style={{ marginLeft: 8 }}
                loading={retentionRunning}
                onClick={onExecuteLogRetention}
              >
                {t('立即执行清理')}
              </Button>
            </Row>

            <Text type='tertiary' size='small'>
              {t(
                '保存后自动清理在下一轮生效；如需立即按新策略清理，请点击“立即执行清理”。',
              )}
            </Text>

            {retentionResult && (
              <div
                style={{
                  marginTop: 12,
                  padding: 12,
                  borderRadius: 8,
                  background: 'var(--semi-color-fill-0)',
                }}
              >
                <Text strong>
                  {retentionResult.preview
                    ? t('清理预览结果')
                    : t('清理执行结果')}
                </Text>
                <div style={{ marginTop: 8 }}>
                  {(retentionResult.database_logs || []).map((item) => (
                    <div key={`db-${item.name}`}>
                      {retentionResult.preview
                        ? t('{{label}}：{{count}} 行命中', {
                            label: t(
                              RETENTION_LOG_TYPE_LABELS[item.name] || item.name,
                            ),
                            count: item.matched,
                          })
                        : t(
                            '{{label}}：{{count}} 行命中，{{deleted}} 行已删除',
                            {
                              label: t(
                                RETENTION_LOG_TYPE_LABELS[item.name] ||
                                  item.name,
                              ),
                              count: item.matched,
                              deleted: item.deleted,
                            },
                          )}
                    </div>
                  ))}
                  {(retentionResult.payloads || []).map((item) => (
                    <div key={`payload-${item.field}`}>
                      {retentionResult.preview
                        ? t('{{label}}：{{count}} 行命中', {
                            label:
                              item.field === 'request'
                                ? t('请求明细')
                                : t('响应明细'),
                            count: item.matched,
                          })
                        : t(
                            '{{label}}：{{count}} 行命中，{{updated}} 行已更新',
                            {
                              label:
                                item.field === 'request'
                                  ? t('请求明细')
                                  : t('响应明细'),
                              count: item.matched,
                              updated: item.updated,
                            },
                          )}
                    </div>
                  ))}
                  <div>
                    {retentionResult.preview
                      ? t('运行日志文件：{{count}} 个文件命中', {
                          count:
                            retentionResult.server_log_files?.matched_files ||
                            0,
                        })
                      : t('运行日志文件：{{count}} 个文件已删除', {
                          count:
                            retentionResult.server_log_files?.deleted_files ||
                            0,
                        })}
                  </div>
                </div>
              </div>
            )}
          </Form>
        </div>
      </Spin>
    </>
  );
}
