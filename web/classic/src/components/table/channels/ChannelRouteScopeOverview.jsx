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

import React, { useCallback, useEffect, useState } from 'react';
import {
  Banner,
  Button,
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

const { Text } = Typography;

// The scope list can hold a thousand entries, so it stays collapsed to a single
// summary row by default; expanding it scrolls within a fixed height instead of
// pushing the channel table further down.
const ChannelRouteScopeOverview = ({ t }) => {
  const [scopes, setScopes] = useState([]);
  const [loading, setLoading] = useState(false);
  const [expanded, setExpanded] = useState(false);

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

  useEffect(() => {
    void loadScopes();
  }, [loadScopes]);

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
        </div>
        <div className='flex items-center gap-1'>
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
        scopes.length === 0 ? (
          <Banner
            type='info'
            description={t('暂无路由 Scope')}
            style={{ marginTop: 8 }}
          />
        ) : (
          <div
            style={{
              display: 'flex',
              flexWrap: 'wrap',
              gap: 8,
              marginTop: 8,
              maxHeight: 148,
              overflowY: 'auto',
            }}
          >
            {scopes.map((scope) => (
              <Tag key={scope.id} color='blue' size='large'>
                {scope.group} / {scope.effective_route_model} / P
                {scope.route_priority} ({scope.total_weight_bps} {t('bps')})
              </Tag>
            ))}
          </div>
        )
      ) : null}
    </div>
  );
};

export default ChannelRouteScopeOverview;
