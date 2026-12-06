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

import React, { useState } from 'react';
import { TabPane, Tabs } from '@douyinfe/semi-ui';
import ChannelHealthRuntimeOverview from './ChannelHealthRuntimeOverview';
import ChannelRouteScopeOverview from './ChannelRouteScopeOverview';

// Both panels sit above the channel table. Keeping them in one tab strip
// saves a full card of vertical space on the default view.
export default function ChannelRoutingPanels({ channelsData }) {
  const [activeKey, setActiveKey] = useState('scope');
  const { t } = channelsData;
  const showHealth =
    Boolean(channelsData.canViewChannelHealthRuntime) &&
    Boolean(channelsData.channelHealthRuntime);

  if (!showHealth) {
    return <ChannelRouteScopeOverview t={t} />;
  }

  return (
    <Tabs
      activeKey={activeKey}
      type='line'
      onChange={setActiveKey}
      className='mb-2'
    >
      <TabPane itemKey='scope' tab={t('路由 Scope')}>
        <ChannelRouteScopeOverview t={t} />
      </TabPane>
      <TabPane itemKey='health' tab={t('渠道健康路由')}>
        <ChannelHealthRuntimeOverview
          runtimeState={channelsData.channelHealthRuntime}
          canConfigure={channelsData.canConfigureChannelHealthRuntime}
          onLocateChannel={channelsData.locateChannelHealthRuntimeEntry}
        />
      </TabPane>
    </Tabs>
  );
}
