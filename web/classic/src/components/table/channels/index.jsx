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

import React, { lazy, Suspense, useEffect, useRef, useState } from 'react';
import { Banner, TabPane, Tabs, Tag } from '@douyinfe/semi-ui';
import { IconAlertTriangle } from '@douyinfe/semi-icons';
import CardPro from '../../common/ui/CardPro';
import ChannelsTable from './ChannelsTable';
import ChannelsActions from './ChannelsActions';
import ChannelsFilters from './ChannelsFilters';
import ChannelsTabs from './ChannelsTabs';
import ChannelHealthRuntimeOverview from './ChannelHealthRuntimeOverview';
import ChannelRouteScopeWorkbench from './ChannelRouteScopeWorkbench';
import ChannelRoutingModeBar from './ChannelRoutingModeBar';
import { useChannelsData } from '../../../hooks/channels/useChannelsData';
import { useIsMobile } from '../../../hooks/common/useIsMobile';
import { createCardProPagination } from '../../../helpers/utils';

const BatchTagModal = lazy(() => import('./modals/BatchTagModal'));
const ModelTestModal = lazy(() => import('./modals/ModelTestModal'));
const ColumnSelectorModal = lazy(() => import('./modals/ColumnSelectorModal'));
const EditChannelModal = lazy(() => import('./modals/EditChannelModal'));
const EditTagModal = lazy(() => import('./modals/EditTagModal'));
const MultiKeyManageModal = lazy(() => import('./modals/MultiKeyManageModal'));
const ChannelUpstreamUpdateModal = lazy(
  () => import('./modals/ChannelUpstreamUpdateModal'),
);

const ChannelsPage = () => {
  const channelsData = useChannelsData();
  const isMobile = useIsMobile();
  const [activeView, setActiveView] = useState('channels');
  const [scopeDraftCount, setScopeDraftCount] = useState(0);
  const viewChosenRef = useRef(false);
  const routingConfig = channelsData.channelRoutingConfig;

  useEffect(() => {
    if (viewChosenRef.current || !routingConfig) return;
    // Open the editor that matches the configured default mode; a later manual
    // tab choice is never overridden.
    setActiveView(
      routingConfig.routing_mode === 'scope' ? 'scope' : 'channels',
    );
  }, [routingConfig]);

  return (
    <>
      {/* Modals */}
      {channelsData.showColumnSelector ? (
        <Suspense fallback={null}>
          <ColumnSelectorModal {...channelsData} />
        </Suspense>
      ) : null}
      {channelsData.showEditTag ? (
        <Suspense fallback={null}>
          <EditTagModal
            visible={channelsData.showEditTag}
            tag={channelsData.editingTag}
            handleClose={() => channelsData.setShowEditTag(false)}
            refresh={channelsData.refresh}
          />
        </Suspense>
      ) : null}
      {channelsData.showBatchSetTag ? (
        <Suspense fallback={null}>
          <BatchTagModal {...channelsData} />
        </Suspense>
      ) : null}
      {channelsData.showModelTestModal ? (
        <Suspense fallback={null}>
          <ModelTestModal {...channelsData} />
        </Suspense>
      ) : null}
      {channelsData.showEdit ? (
        <Suspense fallback={null}>
          <EditChannelModal
            refresh={channelsData.refresh}
            visible={channelsData.showEdit}
            handleClose={channelsData.closeEdit}
            editingChannel={channelsData.editingChannel}
            editFocusTarget={channelsData.editFocusTarget}
            requestHeaderPolicyAuxiliaryRequestsEnabled={
              channelsData.requestHeaderPolicyAuxiliaryRequestsEnabled
            }
            channelRoutingConfig={channelsData.channelRoutingConfig}
          />
        </Suspense>
      ) : null}
      {channelsData.showMultiKeyManageModal ? (
        <Suspense fallback={null}>
          <MultiKeyManageModal
            visible={channelsData.showMultiKeyManageModal}
            onCancel={() => channelsData.setShowMultiKeyManageModal(false)}
            channel={channelsData.currentMultiKeyChannel}
            onRefresh={channelsData.refresh}
          />
        </Suspense>
      ) : null}
      {channelsData.showUpstreamUpdateModal ? (
        <Suspense fallback={null}>
          <ChannelUpstreamUpdateModal
            visible={channelsData.showUpstreamUpdateModal}
            addModels={channelsData.upstreamUpdateAddModels}
            removeModels={channelsData.upstreamUpdateRemoveModels}
            preferredTab={channelsData.upstreamUpdatePreferredTab}
            confirmLoading={channelsData.upstreamApplyLoading}
            onConfirm={channelsData.applyUpstreamUpdates}
            onCancel={channelsData.closeUpstreamUpdateModal}
          />
        </Suspense>
      ) : null}

      {/* Main Content */}
      {channelsData.globalPassThroughEnabled ? (
        <Banner
          type='warning'
          closeIcon={null}
          icon={
            <IconAlertTriangle
              size='large'
              style={{ color: 'var(--semi-color-warning)' }}
            />
          }
          description={channelsData.t(
            '已开启全局请求透传：参数覆写、模型重定向、渠道适配等 NewAPI 内置功能将失效，非最佳实践；如因此产生问题，请勿提交 issue 反馈。',
          )}
          style={{ marginBottom: 12 }}
        />
      ) : null}
      <ChannelRoutingModeBar
        t={channelsData.t}
        config={channelsData.channelRoutingConfig}
        onSaved={channelsData.fetchChannelRoutingConfig}
      />
      <Tabs
        activeKey={activeView}
        type='line'
        onChange={(key) => {
          viewChosenRef.current = true;
          setActiveView(key);
        }}
        className='mb-2'
      >
        <TabPane itemKey='channels' keepDOM tab={channelsData.t('渠道列表')}>
          {channelsData.canViewChannelHealthRuntime ? (
            <ChannelHealthRuntimeOverview
              runtimeState={channelsData.channelHealthRuntime}
              canConfigure={channelsData.canConfigureChannelHealthRuntime}
              onLocateChannel={channelsData.locateChannelHealthRuntimeEntry}
            />
          ) : null}
          <CardPro
            type='type3'
            className='channel-table-card'
            tabsArea={<ChannelsTabs {...channelsData} />}
            actionsArea={<ChannelsActions {...channelsData} />}
            searchArea={<ChannelsFilters {...channelsData} />}
            paginationArea={createCardProPagination({
              currentPage: channelsData.activePage,
              pageSize: channelsData.pageSize,
              total: channelsData.channelCount,
              onPageChange: channelsData.handlePageChange,
              onPageSizeChange: channelsData.handlePageSizeChange,
              pageSizeOpts: channelsData.pageSizeOptions,
              isMobile: isMobile,
              t: channelsData.t,
            })}
            t={channelsData.t}
          >
            <ChannelsTable {...channelsData} />
          </CardPro>
        </TabPane>
        <TabPane
          itemKey='scope'
          keepDOM
          tab={
            <span className='flex items-center gap-2'>
              {channelsData.t('路由 Scope')}
              {scopeDraftCount > 0 ? (
                <Tag color='orange' size='small'>
                  {scopeDraftCount}
                </Tag>
              ) : null}
            </span>
          }
        >
          <div
            className='rounded-xl border p-3'
            style={{ borderColor: 'var(--semi-color-border)' }}
          >
            <ChannelRouteScopeWorkbench
              t={channelsData.t}
              routingConfig={channelsData.channelRoutingConfig}
              onDirtyChange={setScopeDraftCount}
            />
          </div>
        </TabPane>
      </Tabs>
    </>
  );
};

export default ChannelsPage;
