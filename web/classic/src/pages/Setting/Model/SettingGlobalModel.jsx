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

import React, { useEffect, useState, useRef } from 'react';
import { Banner, Button, Col, Form, Row, Spin, Tag } from '@douyinfe/semi-ui';
import {
  compareObjects,
  API,
  showError,
  showSuccess,
  showWarning,
  verifyJSON,
} from '../../../helpers';
import { useTranslation } from 'react-i18next';
import ProtocolConversionPolicyEditor from '../../../components/settings/ProtocolConversionPolicyEditor';

const thinkingExample = JSON.stringify(
  [
    'moonshotai/kimi-k2-thinking',
    'kimi-k2-thinking',
    're:^claude-sonnet-4-5.*',
  ],
  null,
  2,
);

const effortTailExample = JSON.stringify(
  ['gpt-5.1-codex-max', 'qwen-max'],
  null,
  2,
);

const requestBodyLimitPolicyExample = JSON.stringify(
  { enabled: true, ttl_hours: 0 },
  null,
  2,
);

const defaultGlobalSettingInputs = {
  'global.pass_through_request_enabled': false,
  'global.thinking_model_blacklist': '[]',
  'global.effort_tail_model_ids': '[]',
  'global.chat_completions_to_responses_policy': '{}',
  'global.request_body_limit_policy': '{}',
  'general_setting.ping_interval_enabled': false,
  'general_setting.ping_interval_seconds': 60,
};

export default function SettingGlobalModel(props) {
  const { t } = useTranslation();

  const [loading, setLoading] = useState(false);
  const [inputs, setInputs] = useState(defaultGlobalSettingInputs);
  const refForm = useRef();
  const [inputsRow, setInputsRow] = useState(defaultGlobalSettingInputs);
  const chatCompletionsToResponsesPolicyKey =
    'global.chat_completions_to_responses_policy';
  const requestBodyLimitPolicyKey = 'global.request_body_limit_policy';

  const setChatCompletionsToResponsesPolicyValue = (value) => {
    setInputs((prev) => ({
      ...prev,
      [chatCompletionsToResponsesPolicyKey]: value,
    }));
    if (refForm.current) {
      refForm.current.setValue(chatCompletionsToResponsesPolicyKey, value);
    }
  };

  const normalizeValueBeforeSave = (key, value) => {
    if (
      key === 'global.thinking_model_blacklist' ||
      key === 'global.effort_tail_model_ids'
    ) {
      const text = typeof value === 'string' ? value.trim() : '';
      return text === '' ? '[]' : value;
    }
    if (
      key === 'global.chat_completions_to_responses_policy' ||
      key === 'global.request_body_limit_policy'
    ) {
      const text = typeof value === 'string' ? value.trim() : '';
      return text === '' ? '{}' : value;
    }
    return value;
  };

  const validateJSONBeforeSave = (key, value) => {
    if (
      key !== 'global.thinking_model_blacklist' &&
      key !== 'global.effort_tail_model_ids' &&
      key !== 'global.chat_completions_to_responses_policy' &&
      key !== 'global.request_body_limit_policy'
    ) {
      return true;
    }
    const text = typeof value === 'string' ? value.trim() : '';
    if (!text) {
      return true;
    }
    if (!verifyJSON(text)) {
      showError(t('不是合法的 JSON 字符串'));
      return false;
    }
    return true;
  };

  function onSubmit() {
    const updateArray = compareObjects(inputs, inputsRow);
    if (!updateArray.length) return showWarning(t('你似乎并没有修改什么'));
    for (const item of updateArray) {
      if (!validateJSONBeforeSave(item.key, inputs[item.key])) {
        return;
      }
    }
    const requestQueue = updateArray.map((item) => {
      const normalizedValue = normalizeValueBeforeSave(
        item.key,
        inputs[item.key],
      );
      let value = String(normalizedValue);

      return API.put('/api/option/', {
        key: item.key,
        value,
      });
    });
    setLoading(true);
    Promise.all(requestQueue)
      .then((res) => {
        const failedResponse = res.find(
          (item) => item?.data?.success === false,
        );
        if (failedResponse) {
          showError(failedResponse.data?.message || t('保存失败，请重试'));
          return;
        }
        if (requestQueue.length === 1) {
          if (res.includes(undefined)) return;
        } else if (requestQueue.length > 1) {
          if (res.includes(undefined))
            return showError(t('部分保存失败，请重试'));
        }
        showSuccess(t('保存成功'));
        props.refresh();
      })
      .catch(() => {
        showError(t('保存失败，请重试'));
      })
      .finally(() => {
        setLoading(false);
      });
  }

  useEffect(() => {
    const currentInputs = {};
    for (const key of Object.keys(defaultGlobalSettingInputs)) {
      if (props.options[key] !== undefined) {
        let value = props.options[key];
        if (
          key === 'global.thinking_model_blacklist' ||
          key === 'global.effort_tail_model_ids'
        ) {
          try {
            value =
              value && String(value).trim() !== ''
                ? JSON.stringify(JSON.parse(value), null, 2)
                : defaultGlobalSettingInputs[key];
          } catch (error) {
            value = defaultGlobalSettingInputs[key];
          }
        }
        if (
          key === 'global.chat_completions_to_responses_policy' ||
          key === 'global.request_body_limit_policy'
        ) {
          try {
            value =
              value && String(value).trim() !== ''
                ? JSON.stringify(JSON.parse(value), null, 2)
                : defaultGlobalSettingInputs[key];
          } catch (error) {
            value = defaultGlobalSettingInputs[key];
          }
        }
        currentInputs[key] = value;
      } else {
        currentInputs[key] = defaultGlobalSettingInputs[key];
      }
    }

    setInputs(currentInputs);
    setInputsRow(structuredClone(currentInputs));
    if (refForm.current) {
      refForm.current.setValues(currentInputs);
    }
  }, [props.options]);

  return (
    <>
      <Spin spinning={loading}>
        <Form
          values={inputs}
          getFormApi={(formAPI) => (refForm.current = formAPI)}
          style={{ marginBottom: 15 }}
        >
          <Form.Section text={t('全局设置')}>
            <Row>
              <Col xs={24} sm={12} md={8} lg={8} xl={8}>
                <Form.Switch
                  label={t('启用请求透传')}
                  field={'global.pass_through_request_enabled'}
                  onChange={(value) =>
                    setInputs({
                      ...inputs,
                      'global.pass_through_request_enabled': value,
                    })
                  }
                  extraText={t(
                    '开启后，所有请求将直接透传给上游，不会进行任何处理（重定向和渠道适配也将失效）,请谨慎开启',
                  )}
                />
              </Col>
            </Row>
            <Row>
              <Col span={24}>
                <Form.TextArea
                  label={t('跳过思考后缀适配的模型列表')}
                  field={'global.thinking_model_blacklist'}
                  placeholder={t('例如：') + '\n' + thinkingExample}
                  rows={4}
                  rules={[
                    {
                      validator: (rule, value) => {
                        if (!value || value.trim() === '') return true;
                        return verifyJSON(value);
                      },
                      message: t('不是合法的 JSON 字符串'),
                    },
                  ]}
                  extraText={t(
                    '列出的模型会跳过-thinking/-nothinking 后缀的自动适配；以 re: 开头的条目按 Go 正则匹配完整模型名',
                  )}
                  onChange={(value) =>
                    setInputs({
                      ...inputs,
                      'global.thinking_model_blacklist': value,
                    })
                  }
                />
              </Col>
            </Row>
            <Row>
              <Col span={24}>
                <Form.TextArea
                  label={t('名字以思考等级词结尾的真实模型 ID')}
                  field={'global.effort_tail_model_ids'}
                  placeholder={t('例如：') + '\n' + effortTailExample}
                  rows={4}
                  rules={[
                    {
                      validator: (rule, value) => {
                        if (!value || value.trim() === '') return true;
                        return verifyJSON(value);
                      },
                      message: t('不是合法的 JSON 字符串'),
                    },
                  ]}
                  extraText={t(
                    '登记的模型名末尾的 -low/-medium/-high/-max 等词按名字本身保留，不再解析为思考等级后缀',
                  )}
                  onChange={(value) =>
                    setInputs({
                      ...inputs,
                      'global.effort_tail_model_ids': value,
                    })
                  }
                />
              </Col>
            </Row>

            <Form.Section
              text={
                <span style={{ fontSize: 14, fontWeight: 600 }}>
                  {t('请求体 413 选路保护')}
                </span>
              }
            >
              <Row style={{ marginTop: 10 }}>
                <Col span={24}>
                  <Banner
                    type='info'
                    description={t(
                      '开启后，上游返回 413 时会把当前请求体大小记录到所选渠道；后续更大的请求会跳过该渠道，ttl_hours 为 0 表示永久保留。',
                    )}
                  />
                </Col>
              </Row>
              <Row>
                <Col span={24}>
                  <Form.TextArea
                    label={t('策略 JSON')}
                    field={requestBodyLimitPolicyKey}
                    placeholder={
                      t('例如：') + '\n' + requestBodyLimitPolicyExample
                    }
                    rows={4}
                    rules={[
                      {
                        validator: (rule, value) => {
                          if (!value || value.trim() === '') return true;
                          return verifyJSON(value);
                        },
                        message: t('不是合法的 JSON 字符串'),
                      },
                    ]}
                    extraText={t(
                      'enabled=true 表示启用记录和过滤；ttl_hours=0 表示记录永久有效。',
                    )}
                    onChange={(value) =>
                      setInputs({
                        ...inputs,
                        [requestBodyLimitPolicyKey]: value,
                      })
                    }
                  />
                </Col>
              </Row>
            </Form.Section>

            <Form.Section
              text={
                <span
                  style={{
                    fontSize: 14,
                    fontWeight: 600,
                    display: 'inline-flex',
                    alignItems: 'center',
                    gap: 8,
                    flexWrap: 'wrap',
                  }}
                >
                  {t('协议转换兼容配置')}
                  <Tag color='orange' size='small'>
                    {t('测试版')}
                  </Tag>
                </span>
              }
            >
              <Row style={{ marginTop: 10 }}>
                <Col span={24}>
                  <ProtocolConversionPolicyEditor
                    value={inputs[chatCompletionsToResponsesPolicyKey]}
                    passThroughEnabled={
                      inputs['global.pass_through_request_enabled'] === true
                    }
                    onChange={setChatCompletionsToResponsesPolicyValue}
                  />
                </Col>
              </Row>
            </Form.Section>

            <Form.Section
              text={
                <span style={{ fontSize: 14, fontWeight: 600 }}>
                  {t('连接保活设置')}
                </span>
              }
            >
              <Row style={{ marginTop: 10 }}>
                <Col span={24}>
                  <Banner
                    type='warning'
                    description={t(
                      '警告：启用保活后，如果已经写入保活数据后渠道出错，系统无法重试，如果必须开启，推荐设置尽可能大的Ping间隔',
                    )}
                  />
                </Col>
              </Row>
              <Row>
                <Col xs={24} sm={12} md={8} lg={8} xl={8}>
                  <Form.Switch
                    label={t('启用Ping间隔')}
                    field={'general_setting.ping_interval_enabled'}
                    onChange={(value) =>
                      setInputs({
                        ...inputs,
                        'general_setting.ping_interval_enabled': value,
                      })
                    }
                    extraText={t('开启后，将定期发送ping数据保持连接活跃')}
                  />
                </Col>
                <Col xs={24} sm={12} md={8} lg={8} xl={8}>
                  <Form.InputNumber
                    label={t('Ping间隔（秒）')}
                    field={'general_setting.ping_interval_seconds'}
                    onChange={(value) =>
                      setInputs({
                        ...inputs,
                        'general_setting.ping_interval_seconds': value,
                      })
                    }
                    min={1}
                    disabled={!inputs['general_setting.ping_interval_enabled']}
                  />
                </Col>
              </Row>
            </Form.Section>

            <Row>
              <Button size='default' onClick={onSubmit}>
                {t('保存')}
              </Button>
            </Row>
          </Form.Section>
        </Form>
      </Spin>
    </>
  );
}
