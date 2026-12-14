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

import React, { useEffect, useMemo, useState } from 'react';
import {
  Button,
  Input,
  Modal,
  RadioGroup,
  Select,
  Space,
  Tag,
  Toast,
  Typography,
} from '@douyinfe/semi-ui';
import { API } from '../../../helpers';

const { Text } = Typography;

const MODE_OPTIONS = (t) => [
  { label: t('传统模式'), value: 'traditional' },
  { label: t('Scope 模式'), value: 'scope' },
];

const MODE_COLOR = { traditional: 'grey', scope: 'green' };

function rowsFromMap(map, t) {
  return Object.entries(map || {}).map(([key, mode]) => ({
    key,
    mode,
    label: key,
  }));
}

// A runtime switch between the two routing mechanisms plus per-group and
// per-user overrides. Requests resolve user override > group override >
// default mode; the channel-page tabs only decide which editor is shown.
export default function ChannelRoutingModeBar({ t, config, onSaved }) {
  const [saving, setSaving] = useState(false);
  const [overrideVisible, setOverrideVisible] = useState(false);
  const [groupRows, setGroupRows] = useState([]);
  const [userRows, setUserRows] = useState([]);
  const [groupDraft, setGroupDraft] = useState({ key: '', mode: 'scope' });
  const [userDraft, setUserDraft] = useState({ key: '', mode: 'scope' });

  const effectiveDefault = config?.default_mode || config?.routing_mode || '';
  const overrideSummary = useMemo(() => {
    const groups = Object.keys(config?.group_modes || {}).length;
    const users = Object.keys(config?.user_modes || {}).length;
    return { groups, users };
  }, [config]);

  useEffect(() => {
    if (!overrideVisible) return;
    setGroupRows(rowsFromMap(config?.group_modes, t));
    setUserRows(rowsFromMap(config?.user_modes, t));
    setGroupDraft({ key: '', mode: 'scope' });
    setUserDraft({ key: '', mode: 'scope' });
  }, [overrideVisible, config, t]);

  const putModeSetting = async (defaultMode, groupModes, userModes) => {
    setSaving(true);
    try {
      const response = await API.put(
        '/api/channel-route-scopes/mode-setting',
        {
          default_mode: defaultMode,
          group_modes: groupModes,
          user_modes: userModes,
        },
        { skipErrorHandler: true },
      );
      if (!response?.data?.success) {
        throw new Error(response?.data?.message || t('路由模式保存失败'));
      }
      Toast.success(t('路由模式已保存'));
      onSaved?.();
      return true;
    } catch (error) {
      Toast.error(
        error?.response?.data?.message ||
          error?.message ||
          t('路由模式保存失败'),
      );
      return false;
    } finally {
      setSaving(false);
    }
  };

  const changeDefault = (mode) => {
    if (!mode || mode === effectiveDefault) return;
    const base = t(
      '切换后，所有没有分组/用户覆盖的请求将改用新的路由方式；已覆盖的分组和用户不受影响。',
    );
    const content =
      mode === 'scope' && config && !config.migration_ready ? (
        <>
          {base}
          <br />
          {t(
            '当前仍有渠道未回填 Scope 路由字段，切换后这些渠道将不可路由，请先执行迁移。',
          )}
        </>
      ) : (
        base
      );
    Modal.confirm({
      title: t('切换默认路由模式？'),
      content,
      okText: t('切换'),
      cancelText: t('取消'),
      onOk: () =>
        putModeSetting(
          mode,
          config?.group_modes || {},
          config?.user_modes || {},
        ),
    });
  };

  const addGroupRow = () => {
    const key = groupDraft.key.trim();
    if (!key) {
      Toast.error(t('请填写分组名称'));
      return;
    }
    if (groupRows.some((row) => row.key === key)) {
      Toast.error(t('该分组已存在覆盖'));
      return;
    }
    setGroupRows((rows) => [...rows, { key, mode: groupDraft.mode }]);
    setGroupDraft({ key: '', mode: 'scope' });
  };

  const addUserRow = () => {
    const key = userDraft.key.trim();
    if (!/^\d+$/.test(key) || Number(key) <= 0) {
      Toast.error(t('用户 ID 必须是正整数'));
      return;
    }
    if (userRows.some((row) => row.key === key)) {
      Toast.error(t('该用户已存在覆盖'));
      return;
    }
    setUserRows((rows) => [...rows, { key, mode: userDraft.mode }]);
    setUserDraft({ key: '', mode: 'scope' });
  };

  const saveOverrides = async () => {
    const groupModes = Object.fromEntries(
      groupRows.map((row) => [row.key, row.mode]),
    );
    const userModes = Object.fromEntries(
      userRows.map((row) => [row.key, row.mode]),
    );
    // Keep an unset default unset: saving only overrides must not pin the
    // deployment to today's env-driven default.
    const ok = await putModeSetting(
      config?.default_mode || '',
      groupModes,
      userModes,
    );
    if (ok) setOverrideVisible(false);
  };

  if (!config) return null;

  return (
    <div className='mb-2'>
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <Space wrap align='center'>
          <Text strong>{t('路由模式')}</Text>
          <RadioGroup
            type='button'
            value={effectiveDefault || 'traditional'}
            options={MODE_OPTIONS(t)}
            onChange={(event) => changeDefault(event.target.value)}
            disabled={saving}
          />
          <Text type='tertiary' size='small'>
            {config.routing_mode === 'scope'
              ? t('当前按 Scope 模式选路')
              : t('当前按传统模式选路')}
          </Text>
          {overrideSummary.groups > 0 || overrideSummary.users > 0 ? (
            <Tag color='blue' size='small'>
              {t('覆盖：分组 {{groups}} · 用户 {{users}}', {
                groups: overrideSummary.groups,
                users: overrideSummary.users,
              })}
            </Tag>
          ) : null}
          {config.shadow_enabled ? (
            <Tag color='orange' size='small'>
              {t('影子模式对比已开启')}
            </Tag>
          ) : null}
          {!config.migration_ready ? (
            <Tag color='red' size='small'>
              {t('部分渠道未回填 Scope 路由字段，启用前请先执行迁移')}
            </Tag>
          ) : null}
        </Space>
        <Button
          size='small'
          theme='light'
          onClick={() => setOverrideVisible(true)}
          disabled={saving}
        >
          {t('管理分组/用户覆盖')}
        </Button>
      </div>

      <Modal
        title={t('分组与用户路由覆盖')}
        visible={overrideVisible}
        onCancel={() => setOverrideVisible(false)}
        onOk={saveOverrides}
        okText={t('保存')}
        cancelText={t('取消')}
        confirmLoading={saving}
        width={640}
      >
        <div className='mb-4'>
          <Text strong>{t('分组覆盖')}</Text>
          <div className='mt-2 flex items-center gap-2'>
            <Input
              value={groupDraft.key}
              onChange={(value) => setGroupDraft((d) => ({ ...d, key: value }))}
              placeholder={t('分组名称')}
              style={{ width: 180 }}
            />
            <Select
              value={groupDraft.mode}
              onChange={(mode) => setGroupDraft((d) => ({ ...d, mode }))}
              optionList={MODE_OPTIONS(t)}
              style={{ width: 140 }}
            />
            <Button size='small' onClick={addGroupRow}>
              {t('添加')}
            </Button>
          </div>
          <div className='mt-2 flex flex-col gap-1'>
            {groupRows.map((row) => (
              <div
                key={row.key}
                className='flex items-center justify-between rounded-lg px-2 py-1'
                style={{ backgroundColor: 'var(--semi-color-fill-0)' }}
              >
                <Text>{row.label}</Text>
                <Space>
                  <Tag color={MODE_COLOR[row.mode]} size='small'>
                    {row.mode === 'scope' ? t('Scope 模式') : t('传统模式')}
                  </Tag>
                  <Button
                    size='small'
                    theme='borderless'
                    type='danger'
                    onClick={() =>
                      setGroupRows((rows) =>
                        rows.filter((item) => item.key !== row.key),
                      )
                    }
                  >
                    {t('删除')}
                  </Button>
                </Space>
              </div>
            ))}
            {groupRows.length === 0 ? (
              <Text type='tertiary' size='small'>
                {t('暂无分组覆盖')}
              </Text>
            ) : null}
          </div>
        </div>
        <div>
          <Text strong>{t('用户覆盖')}</Text>
          <div className='mt-2 flex items-center gap-2'>
            <Input
              value={userDraft.key}
              onChange={(value) => setUserDraft((d) => ({ ...d, key: value }))}
              placeholder={t('用户 ID')}
              style={{ width: 180 }}
            />
            <Select
              value={userDraft.mode}
              onChange={(mode) => setUserDraft((d) => ({ ...d, mode }))}
              optionList={MODE_OPTIONS(t)}
              style={{ width: 140 }}
            />
            <Button size='small' onClick={addUserRow}>
              {t('添加')}
            </Button>
          </div>
          <div className='mt-2 flex flex-col gap-1'>
            {userRows.map((row) => (
              <div
                key={row.key}
                className='flex items-center justify-between rounded-lg px-2 py-1'
                style={{ backgroundColor: 'var(--semi-color-fill-0)' }}
              >
                <Text>#{row.label}</Text>
                <Space>
                  <Tag color={MODE_COLOR[row.mode]} size='small'>
                    {row.mode === 'scope' ? t('Scope 模式') : t('传统模式')}
                  </Tag>
                  <Button
                    size='small'
                    theme='borderless'
                    type='danger'
                    onClick={() =>
                      setUserRows((rows) =>
                        rows.filter((item) => item.key !== row.key),
                      )
                    }
                  >
                    {t('删除')}
                  </Button>
                </Space>
              </div>
            ))}
            {userRows.length === 0 ? (
              <Text type='tertiary' size='small'>
                {t('暂无用户覆盖')}
              </Text>
            ) : null}
          </div>
        </div>
      </Modal>
    </div>
  );
}
