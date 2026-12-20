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

import React, { useCallback, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import {
  Button,
  Modal,
  Popover,
  Select,
  Switch,
  Tag,
  Tooltip,
  Typography,
} from '@douyinfe/semi-ui';
import {
  IconChevronDown,
  IconChevronUp,
  IconDelete,
  IconMenu,
} from '@douyinfe/semi-icons';

import HeaderProfileLibrary from './HeaderProfileLibrary.jsx';
import { getHeaderProfileCategoryLabel } from './headerProfile.helpers.js';
import { useIsMobile } from '../../../../hooks/common/useIsMobile';

const { Text } = Typography;

const HeaderProfileStrategySection = ({
  loading = false,
  strategy,
  selectedItems = [],
  profiles = [],
  deletingProfileId = '',
  showLegacyBanner = false,
  passthroughWarning = '',
  auxiliaryPolicyEnabled = true,
  auxiliaryPolicyGlobalEnabled = true,
  onAuxiliaryPolicyChange,
  requireCodexIdentity = false,
  onRequireCodexIdentityChange,
  onEnabledChange,
  onModeChange,
  onPassthroughModeChange,
  onToggleSelect,
  onRemoveSelected,
  onClearSelected,
  onReorderSelected,
  onCreateProfile,
  onEditProfile,
  onDeleteProfile,
  onImportLegacy,
  openLibrarySignal = 0,
  onOpenNestedModal,
}) => {
  const { t } = useTranslation();
  const isMobile = useIsMobile();
  const [libraryVisible, setLibraryVisible] = useState(false);
  const [draggedProfileId, setDraggedProfileId] = useState('');
  const [dragOverProfileId, setDragOverProfileId] = useState('');
  const [dragOverPosition, setDragOverPosition] = useState('before');

  const selectedCount = selectedItems.length;
  const auxiliaryPolicyEffective =
    auxiliaryPolicyGlobalEnabled && auxiliaryPolicyEnabled;
  const codexProfileSelected = (strategy?.selectedProfileIds || []).some((id) =>
    /^codex-(cli|desktop)(@|$)/.test(String(id)),
  );
  const auxiliarySwitchDisabled = !auxiliaryPolicyGlobalEnabled;
  const auxiliaryScopeText = auxiliaryPolicyGlobalEnabled
    ? t(
        '主 API 请求始终应用请求头策略；辅助请求可按渠道关闭，用于排查模型测试、同步、余额查询等路径。',
      )
    : t(
        '全局辅助请求头策略已关闭，本渠道设置暂不生效；主 API 请求仍会应用上方请求头策略。',
      );
  const auxiliaryHelpText = auxiliaryPolicyGlobalEnabled
    ? t(
        '开启后，模型测试、模型同步、余额查询等辅助请求也会套用当前客户端模板。关闭后，仅主 API 请求套用模板。该设置只统一请求头特征，不保证隐藏中转链路。',
      )
    : t(
        '全局辅助请求头策略已关闭，本渠道开关暂不生效。主 API 请求仍会套用当前客户端模板。',
      );
  const modeOptions = useMemo(
    () => [
      { label: t('固定'), value: 'fixed' },
      { label: t('轮询'), value: 'round_robin' },
      { label: t('随机'), value: 'random' },
    ],
    [t],
  );
  const passthroughModeOptions = useMemo(
    () => [
      { label: t('自动'), value: 'auto' },
      { label: t('只用模板值'), value: 'none' },
      { label: t('透传'), value: 'passthrough' },
    ],
    [t],
  );
  const passthroughMode = ['none', 'passthrough', 'auto'].includes(
    strategy?.passthroughMode,
  )
    ? strategy.passthroughMode
    : 'auto';
  const passthroughModeHintText =
    passthroughMode === 'none'
      ? t('只用模板值：不透传客户端的 Codex 动态请求头。')
      : passthroughMode === 'passthrough'
        ? t('透传：原样转发客户端的 Codex 动态请求头，且必须全部覆盖。')
        : t('自动：仅当渠道已有透传配置时才启用透传。');
  const selectionHint = !strategy.enabled
    ? t('未启用模板，不会修改固定请求头')
    : strategy.mode === 'fixed'
      ? t('固定模式只使用一个模板，重新选择会直接替换')
      : strategy.mode === 'round_robin'
        ? t('轮询模式支持多选，并按列表顺序依次使用')
        : t('随机模式支持多选，并在每次请求时随机挑选使用');
  const multiTemplateMode =
    strategy.mode === 'round_robin' || strategy.mode === 'random';
  const libraryButtonText =
    selectedCount === 0
      ? t('选择模板')
      : multiTemplateMode
        ? t('添加/管理模板')
        : t('更换模板');
  const libraryTitle = multiTemplateMode
    ? t('管理客户端模板')
    : t('选择客户端模板');
  const selectionError =
    strategy.enabled && selectedCount === 0
      ? t('已启用客户端模板，但还没有选择模板')
      : '';
  const modeLabel = modeOptions.find(
    (item) => item.value === strategy.mode,
  )?.label;
  const selectedSummaryText =
    !strategy.enabled && selectedCount > 0
      ? t('已选择 {{count}} 个模板，启用后生效', { count: selectedCount })
      : selectedCount === 0
        ? t('未选择任何模板')
        : strategy.mode === 'round_robin'
          ? t('已选择 {{count}} 个，按顺序轮询', { count: selectedCount })
          : strategy.mode === 'random'
            ? t('已选择 {{count}} 个，随机取用', { count: selectedCount })
            : t('固定使用 {{name}}', {
                name: selectedItems[0]?.name || t('当前选择'),
              });

  const resetDragState = useCallback(() => {
    setDraggedProfileId('');
    setDragOverProfileId('');
    setDragOverPosition('before');
  }, []);

  const openLibrary = useCallback(() => {
    onOpenNestedModal?.();
    setLibraryVisible(true);
  }, [onOpenNestedModal]);

  React.useEffect(() => {
    if (!openLibrarySignal) {
      return;
    }
    openLibrary();
  }, [openLibrary, openLibrarySignal]);

  const handleDragStart = useCallback((event, profileId) => {
    setDraggedProfileId(profileId);
    event.dataTransfer.effectAllowed = 'move';
    event.dataTransfer.setData('text/plain', profileId);
  }, []);

  const handleDragOver = useCallback(
    (event, profileId) => {
      event.preventDefault();
      if (!draggedProfileId || draggedProfileId === profileId) {
        return;
      }
      const rect = event.currentTarget.getBoundingClientRect();
      const position =
        event.clientY - rect.top > rect.height / 2 ? 'after' : 'before';
      setDragOverProfileId(profileId);
      setDragOverPosition(position);
      event.dataTransfer.dropEffect = 'move';
    },
    [draggedProfileId],
  );

  const handleDrop = useCallback(
    (event, profileId) => {
      event.preventDefault();
      const sourceId =
        draggedProfileId || event.dataTransfer.getData('text/plain');
      const position =
        dragOverProfileId === profileId ? dragOverPosition : 'before';
      onReorderSelected(sourceId, profileId, position);
      resetDragState();
    },
    [
      dragOverPosition,
      dragOverProfileId,
      draggedProfileId,
      onReorderSelected,
      resetDragState,
    ],
  );

  return (
    <div className='flex flex-col gap-2.5 min-w-0'>
      <div className='flex items-start justify-between gap-3 flex-wrap'>
        <div className='min-w-0'>
          <div className='flex items-center gap-2 flex-wrap'>
            <Text strong size='small'>
              {t('客户端模板')}
            </Text>
            <Tag size='small' color='blue'>
              {t('推荐入口')}
            </Tag>
            <Tag size='small' color={strategy.enabled ? 'blue' : 'grey'}>
              {strategy.enabled ? t('已启用') : t('未启用')}
            </Tag>
            {strategy.enabled && modeLabel && (
              <Tag size='small'>{modeLabel}</Tag>
            )}
          </div>
          <div className='mt-1'>
            <Text type='tertiary' size='small'>
              {t(
                '大多数渠道只用这里。固定模式选择一个模板；轮询或随机模式可以添加多个模板。',
              )}
            </Text>
          </div>
        </div>
        <div className='flex items-center gap-2 shrink-0'>
          <Text type='tertiary' size='small'>
            {t('启用模板')}
          </Text>
          <Switch
            size='small'
            checked={strategy.enabled === true}
            onChange={(checked) => onEnabledChange?.(checked)}
            aria-label={t('启用模板')}
          />
        </div>
      </div>

      {passthroughWarning && (
        <div
          className='rounded-lg px-3 py-2'
          style={{
            backgroundColor: 'var(--semi-color-warning-light-default)',
            border: '1px solid var(--semi-color-warning-light-active)',
          }}
        >
          <div className='flex items-center gap-2 flex-wrap min-w-0'>
            <Tag color='orange' size='small'>
              {t('需透传')}
            </Tag>
            <Text type='tertiary' size='small'>
              {passthroughWarning}
            </Text>
          </div>
        </div>
      )}

      {showLegacyBanner && (
        <div
          className='rounded-lg px-3 py-2'
          style={{
            backgroundColor: 'var(--semi-color-warning-light-default)',
            border: '1px solid var(--semi-color-warning-light-active)',
          }}
        >
          <div className='flex items-center justify-between gap-2 flex-wrap'>
            <div className='flex items-center gap-2 flex-wrap min-w-0'>
              <Tag color='orange' size='small'>
                {t('旧覆盖待导入')}
              </Tag>
              <Text type='tertiary' size='small'>
                {t(
                  '当前仍保留旧的 header_override，建议导入为请求头模板后统一管理',
                )}
              </Text>
            </div>
            <Button
              size='small'
              type='warning'
              theme='solid'
              onClick={onImportLegacy}
            >
              {t('导入')}
            </Button>
          </div>
        </div>
      )}

      <div
        className='rounded-lg p-2.5 min-w-0'
        style={{
          backgroundColor: 'var(--semi-color-fill-0)',
          border: '1px solid var(--semi-color-fill-2)',
        }}
      >
        <div className='flex items-start justify-between gap-3 flex-wrap'>
          <div className='min-w-0 flex-1'>
            <div className='flex items-center gap-2 flex-wrap'>
              <Text strong size='small'>
                {t('当前选择')}
              </Text>
            </div>
            <div className='mt-1'>
              <Text type='tertiary' size='small'>
                {selectedSummaryText}
              </Text>
            </div>
          </div>
          <div className='flex items-center gap-2 flex-wrap'>
            <Button
              size='small'
              type={selectedCount === 0 ? 'primary' : 'tertiary'}
              onClick={openLibrary}
            >
              {libraryButtonText}
            </Button>
            {selectedCount > 0 && (
              <Button size='small' type='tertiary' onClick={onClearSelected}>
                {t('清空')}
              </Button>
            )}
          </div>
        </div>
        {strategy.enabled && (
          <div
            className='mt-2 rounded-md px-2.5 py-2'
            style={{
              backgroundColor: 'var(--semi-color-bg-0)',
              border: '1px solid var(--semi-color-border)',
            }}
          >
            <div className='flex items-start justify-between gap-3 flex-wrap'>
              <div className='min-w-0 flex-1'>
                <Text strong size='small'>
                  {t('多模板使用方式')}
                </Text>
                <Text type='tertiary' size='small' className='block mt-1'>
                  {selectionHint}
                </Text>
              </div>
              <Select
                size='small'
                style={{ minWidth: 128 }}
                value={strategy.mode}
                optionList={modeOptions}
                onChange={(value) => onModeChange(value || 'fixed')}
                aria-label={t('选择请求头模板使用方式')}
              />
            </div>
          </div>
        )}
        {selectionError && (
          <Text type='danger' size='small' className='mt-2 block'>
            {selectionError}
          </Text>
        )}
        {selectedCount === 0 ? (
          <div className='mt-2'>
            <Text type='tertiary' size='small'>
              {selectionHint}
            </Text>
          </div>
        ) : (
          <div className='mt-2 flex flex-col gap-1.5 min-w-0' role='list'>
            {selectedItems.map((profile, index) => {
              const showOrder = strategy.mode === 'round_robin';
              const isDragging = draggedProfileId === profile.id;
              const isDragTarget = dragOverProfileId === profile.id;
              const previousProfileId = selectedItems[index - 1]?.id;
              const nextProfileId = selectedItems[index + 1]?.id;

              return (
                <Tooltip
                  key={profile.id}
                  position='topLeft'
                  content={
                    <pre
                      className='mb-0 text-xs leading-5 whitespace-pre-wrap break-all max-h-64 overflow-auto'
                      style={{ maxWidth: 'min(420px, 80vw)' }}
                    >
                      {profile.previewText || t('暂无可预览内容')}
                    </pre>
                  }
                >
                  <div
                    role='listitem'
                    className='flex items-center justify-between gap-2 rounded-md px-2.5 py-1.5 transition-colors'
                    style={{
                      backgroundColor: 'var(--semi-color-bg-1)',
                      border: isDragTarget
                        ? '1px solid var(--semi-color-primary)'
                        : '1px solid var(--semi-color-fill-2)',
                      opacity: isDragging ? 0.6 : 1,
                      borderTopWidth:
                        isDragTarget && dragOverPosition === 'before' ? 2 : 1,
                      borderBottomWidth:
                        isDragTarget && dragOverPosition === 'after' ? 2 : 1,
                    }}
                    draggable={showOrder && selectedCount > 1}
                    onDragStart={(event) => handleDragStart(event, profile.id)}
                    onDragOver={(event) => handleDragOver(event, profile.id)}
                    onDrop={(event) => handleDrop(event, profile.id)}
                    onDragEnd={resetDragState}
                  >
                    <div className='flex items-center gap-2 min-w-0'>
                      {showOrder && (
                        <IconMenu
                          style={{ color: 'var(--semi-color-text-2)' }}
                        />
                      )}
                      <div className='min-w-0'>
                        <div className='flex items-center gap-1.5 flex-wrap'>
                          <Text
                            strong
                            size='small'
                            ellipsis={{ showTooltip: true }}
                            style={{ maxWidth: 260 }}
                          >
                            {profile.name}
                          </Text>
                          <Tag size='small'>
                            {getHeaderProfileCategoryLabel(t, profile.category)}
                          </Tag>
                          {profile.missing && (
                            <Tag color='red' size='small'>
                              {t('已不存在')}
                            </Tag>
                          )}
                        </div>
                        <div>
                          <Text type='tertiary' size='small'>
                            {showOrder
                              ? t('顺序 {{index}}', { index: index + 1 })
                              : strategy.mode === 'random'
                                ? t('随机候选')
                                : t('固定选择')}
                          </Text>
                        </div>
                      </div>
                    </div>
                    <div className='flex items-center gap-1 shrink-0'>
                      {isMobile && showOrder && selectedCount > 1 && (
                        <>
                          <Button
                            size='small'
                            type='tertiary'
                            icon={<IconChevronUp />}
                            disabled={index === 0}
                            aria-label={t('上移')}
                            onClick={() => {
                              if (!previousProfileId) {
                                return;
                              }
                              onReorderSelected(
                                profile.id,
                                previousProfileId,
                                'before',
                              );
                            }}
                          />
                          <Button
                            size='small'
                            type='tertiary'
                            icon={<IconChevronDown />}
                            disabled={index === selectedCount - 1}
                            aria-label={t('下移')}
                            onClick={() => {
                              if (!nextProfileId) {
                                return;
                              }
                              onReorderSelected(
                                profile.id,
                                nextProfileId,
                                'after',
                              );
                            }}
                          />
                        </>
                      )}
                      <Button
                        size='small'
                        type='tertiary'
                        icon={<IconDelete />}
                        aria-label={t('移除请求头模板 {{name}}', {
                          name: profile.name,
                        })}
                        onClick={() => onRemoveSelected(profile.id)}
                      />
                    </div>
                  </div>
                </Tooltip>
              );
            })}
          </div>
        )}
        <div
          className='mt-2 pt-2 flex items-center justify-between gap-3 flex-wrap'
          style={{ borderTop: '1px solid var(--semi-color-border)' }}
        >
          <div className='min-w-0 flex-1'>
            <div className='flex items-center gap-1.5 flex-wrap min-w-0'>
              <Text strong size='small'>
                {t('应用范围')}
              </Text>
              <Tag
                color={auxiliaryPolicyEffective ? 'blue' : 'grey'}
                size='small'
              >
                {auxiliaryPolicyEffective ? t('已应用') : t('不应用')}
              </Tag>
              {!auxiliaryPolicyGlobalEnabled && (
                <Tag color='orange' size='small'>
                  {t('全局已关闭')}
                </Tag>
              )}
            </div>
            <Text type='tertiary' size='small' className='block mt-1'>
              {auxiliaryScopeText}
            </Text>
          </div>
          <div className='flex items-center gap-2 shrink-0'>
            <div className='flex items-center gap-1'>
              <Text type='tertiary' size='small'>
                {t('辅助请求')}
              </Text>
              <Popover
                content={
                  <div className='p-2 max-w-[360px] text-[var(--semi-color-text-2)] text-sm'>
                    {auxiliaryHelpText}
                  </div>
                }
                trigger={isMobile ? 'click' : 'hover'}
                position='topRight'
              >
                <Button
                  size='small'
                  type='tertiary'
                  theme='borderless'
                  className='!px-1 !h-5'
                  aria-label={t('辅助请求说明')}
                >
                  <Tag color='grey' size='small'>
                    ?
                  </Tag>
                </Button>
              </Popover>
            </div>
            <Switch
              size='small'
              checked={auxiliaryPolicyEnabled}
              disabled={auxiliarySwitchDisabled}
              onChange={(checked) => onAuxiliaryPolicyChange?.(checked)}
              aria-label={t('辅助请求应用渠道请求头策略')}
            />
          </div>
        </div>
        {codexProfileSelected ? (
          <>
            <div
              className='mt-2 pt-2 flex items-center justify-between gap-3 flex-wrap'
              style={{ borderTop: '1px solid var(--semi-color-border)' }}
            >
              <div className='min-w-0 flex-1'>
                <div className='flex items-center gap-1.5 flex-wrap min-w-0'>
                  <Text strong size='small'>
                    {t('Codex 动态请求头透传')}
                  </Text>
                  <Tag
                    color={passthroughMode === 'auto' ? 'grey' : 'blue'}
                    size='small'
                  >
                    {
                      passthroughModeOptions.find(
                        (item) => item.value === passthroughMode,
                      )?.label
                    }
                  </Tag>
                </div>
                <Text type='tertiary' size='small' className='block mt-1'>
                  {passthroughModeHintText}
                </Text>
              </div>
              <Select
                size='small'
                style={{ minWidth: 128 }}
                value={passthroughMode}
                optionList={passthroughModeOptions}
                onChange={(value) => onPassthroughModeChange?.(value || 'auto')}
                aria-label={t('Codex 动态请求头透传')}
              />
            </div>
            <div
              className='mt-2 pt-2 flex items-center justify-between gap-3 flex-wrap'
              style={{ borderTop: '1px solid var(--semi-color-border)' }}
            >
              <div className='min-w-0 flex-1'>
                <div className='flex items-center gap-1.5 flex-wrap min-w-0'>
                  <Text strong size='small'>
                    {t('要求 Codex 身份校验')}
                  </Text>
                  <Tag
                    color={requireCodexIdentity ? 'orange' : 'grey'}
                    size='small'
                  >
                    {requireCodexIdentity
                      ? t('仅 Codex 客户端')
                      : t('任意客户端')}
                  </Tag>
                </div>
                <Text type='tertiary' size='small' className='block mt-1'>
                  {t(
                    '关闭时不限制接入使用的 agent；仅当上游要求 x-codex-* 身份头时开启',
                  )}
                </Text>
              </div>
              <Switch
                size='small'
                checked={requireCodexIdentity}
                onChange={(checked) => onRequireCodexIdentityChange?.(checked)}
                aria-label={t('要求 Codex 身份校验')}
              />
            </div>
          </>
        ) : null}
      </div>

      <Modal
        title={libraryTitle}
        visible={libraryVisible}
        width={
          isMobile ? 'calc(100vw - 16px)' : 'min(920px, calc(100vw - 24px))'
        }
        style={isMobile ? { margin: '8px auto' } : undefined}
        onCancel={() => setLibraryVisible(false)}
        bodyStyle={{
          maxHeight: isMobile ? 'calc(100vh - 188px)' : '72vh',
          overflowY: 'auto',
          overflowX: 'hidden',
          padding: isMobile ? '8px 0 4px' : undefined,
        }}
        footer={
          <Button onClick={() => setLibraryVisible(false)}>{t('完成')}</Button>
        }
      >
        <HeaderProfileLibrary
          profiles={profiles}
          selectedProfiles={selectedItems}
          selectedProfileIds={strategy.selectedProfileIds}
          strategyMode={strategy.mode}
          loading={loading}
          deletingProfileId={deletingProfileId}
          onToggleSelect={onToggleSelect}
          onCreate={onCreateProfile}
          onEdit={onEditProfile}
          onDelete={onDeleteProfile}
        />
      </Modal>
    </div>
  );
};

export default HeaderProfileStrategySection;
