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
  lazy,
  Suspense,
  useEffect,
  useState,
  useRef,
  useMemo,
} from 'react';
import { useTranslation } from 'react-i18next';
import {
  API,
  showError,
  showInfo,
  showSuccess,
  verifyJSON,
} from '../../../../helpers';
import { useIsMobile } from '../../../../hooks/common/useIsMobile';
import {
  CHANNEL_OPTIONS,
  MODEL_FETCHABLE_CHANNEL_TYPES,
  RESPONSES_BOOTSTRAP_RECOVERY_CHANNEL_TYPES,
} from '../../../../constants';
import {
  SideSheet,
  Space,
  Spin,
  Button,
  Typography,
  Checkbox,
  Banner,
  Modal,
  ImagePreview,
  Card,
  Tag,
  Avatar,
  Form,
  Row,
  Col,
  Highlight,
  Input,
  Tooltip,
  Collapse,
  Dropdown,
} from '@douyinfe/semi-ui';
import {
  getChannelModels,
  copy,
  getChannelIcon,
  getModelCategories,
  selectFilter,
} from '../../../../helpers';
import HeaderProfileStrategySection from './HeaderProfileStrategySection';
import JSONEditor from '../../../common/ui/JSONEditor';
import ChannelKeyDisplay from '../../../common/ui/ChannelKeyDisplay';
import { useSecureVerification } from '../../../../hooks/common/useSecureVerification';
import { parseChannelConnectionString } from '../../../../helpers/token';
import { normalizeHeaderTemplateContent } from '../../../../helpers/headerOverrideUserAgent';
import { createApiCalls } from '../../../../services/secureVerification';
import {
  collectInvalidStatusCodeEntries,
  collectNewDisallowedStatusCodeRedirects,
} from './statusCodeRiskGuard';
import {
  CLAUDE_USAGE_CACHE_SCOPE_DEFAULT,
  CLAUDE_USAGE_CACHE_SCOPE_OPTIONS,
  claudeUsageCacheScopeToSettingsValue,
  claudeUsageCacheScopeToUiValue,
  normalizeClaudeUsageCacheScope,
} from '../../../../helpers/claudeUsageCacheScope';
import {
  RESPONSES_COMPACT_AUTO_FALLBACK_RETRY_INTERVAL_HOURS_DEFAULT,
  RESPONSES_COMPACT_AUTO_FALLBACK_RETRY_INTERVAL_HOURS_MAX,
  RESPONSES_COMPACT_AUTO_FALLBACK_RETRY_INTERVAL_HOURS_MIN,
  RESPONSES_COMPACT_CONTEXT_FALLBACK_DEFAULT,
  RESPONSES_COMPACT_NAMESPACE_UNSUPPORTED_PREFERENCE_DEFAULT,
  RESPONSES_COMPACT_MODE_DEFAULT,
  RESPONSES_COMPACT_MODE_OPTIONS,
  RESPONSES_COMPACT_SUMMARY_FALLBACK_MODELS_DEFAULT,
  RESPONSES_COMPACT_SUMMARY_MODEL_FALLBACK_DEFAULT,
  RESPONSES_REMOTE_COMPACTION_FIRST_DATA_TIMEOUT_SECONDS_DEFAULT,
  RESPONSES_REMOTE_COMPACTION_FIRST_DATA_TIMEOUT_SECONDS_MAX,
  RESPONSES_UPSTREAM_PROFILE_DEFAULT,
  RESPONSES_UPSTREAM_PROFILE_OPTIONS,
  RESPONSES_UPSTREAM_PROFILE_SELECT_DEFAULT,
  buildResponsesCompactSettings,
  clearResponsesCompactSettings,
  getResponsesCompactModeFromSettings,
  hasResponsesProxyCompatibilityProfile,
  normalizeResponsesCompactAutoFallbackRetryIntervalHours,
  normalizeResponsesCompactNamespaceUnsupportedPreference,
  normalizeResponsesCompactMode,
  normalizeResponsesCompactSummaryFallbackModels,
  normalizeResponsesRemoteCompactionFirstDataTimeoutSeconds,
  normalizeResponsesUpstreamProfile,
  resetResponsesCompactAutoFallbackOnModeChange,
} from '../../../../helpers/responsesCompactSettings.js';
import {
  applyHeaderProfileStrategyToChannelInputs,
  buildProfileItems,
  buildSelectedProfileItems,
  clearParamOverridePreservingUserAgentPassHeaders,
  createLegacyHeaderProfileDraft,
  disableEmptyHeaderProfileStrategy,
  getHeaderProfileStrategyFromSettings,
  applyHeaderProfileStrategyPatch,
  mergeChannelSubmitFormValues,
  removeEquivalentVersionedProfileIds,
  replaceSelectedProfilePreservingOrder,
  reorderSelectedProfileIds,
  toggleSelectedProfile,
} from './headerProfile.helpers.js';
import { MODEL_TEST_EDIT_TARGETS } from '../modelTestRuntimeConfig';
import {
  IconSave,
  IconClose,
  IconServer,
  IconSetting,
  IconCode,
  IconCopy,
  IconGlobe,
  IconBolt,
  IconSearch,
  IconChevronDown,
} from '@douyinfe/semi-icons';
import {
  resolveCapabilityLabel,
  resolveCapabilitySourceLabel,
  resolveObservationStatusLabel,
} from './encryptedReplayCapabilityLabels';
const { Text, Title } = Typography;

const ModelSelectModal = lazy(() => import('./ModelSelectModal'));
const SingleModelSelectModal = lazy(() => import('./SingleModelSelectModal'));
const OllamaModelModal = lazy(() => import('./OllamaModelModal'));
const CodexOAuthModal = lazy(() => import('./CodexOAuthModal'));
const ParamOverrideEditorModal = lazy(
  () => import('./ParamOverrideEditorModal'),
);
const HeaderProfileEditorModal = lazy(
  () => import('./HeaderProfileEditorModal'),
);
const SecureVerificationModal = lazy(
  () => import('../../../common/modals/SecureVerificationModal'),
);
const StatusCodeRiskGuardModal = lazy(
  () => import('./StatusCodeRiskGuardModal'),
);

const MODEL_MAPPING_EXAMPLE = {
  'gpt-3.5-turbo': 'gpt-3.5-turbo-0125',
};

const STATUS_CODE_MAPPING_EXAMPLE = {
  400: '500',
};

const REGION_EXAMPLE = {
  default: 'global',
  'gemini-1.5-pro-002': 'europe-west2',
  'gemini-1.5-flash-002': 'europe-west2',
  'claude-3-5-sonnet-20240620': 'europe-west1',
};
const UPSTREAM_DETECTED_MODEL_PREVIEW_LIMIT = 8;
const ADVANCED_SETTINGS_EXPANDED_KEY = 'channel-advanced-settings-expanded';
const SILICONFLOW_PROVIDER_NAME = 'SiliconFlow';

const DESKTOP_CHANNEL_SHEET_WIDTH = 720;
const DESKTOP_ADVANCED_SETTINGS_PANEL_WIDTH = 600;
const MIN_VIEWPORT_FOR_DETACHED_ADVANCED_PANEL =
  DESKTOP_CHANNEL_SHEET_WIDTH + DESKTOP_ADVANCED_SETTINGS_PANEL_WIDTH + 64;

const SOFT_SECTION_STYLE = {
  backgroundColor: 'var(--semi-color-bg-0)',
  border: '1px solid var(--semi-color-border)',
  boxShadow: 'none',
};

const CHANNEL_EDIT_FOCUS_TARGETS = {
  HEADER_CONFIG: 'header-config',
  PARAM_OVERRIDE: 'param-override',
  PROXY: 'proxy',
  MODEL_MAPPING: 'model-mapping',
};

const normalizeCollapseKeys = (activeKey) => {
  if (Array.isArray(activeKey)) {
    return activeKey.filter(Boolean);
  }
  return activeKey ? [activeKey] : [];
};

const supportsResponsesBootstrapRecovery = (channelType) =>
  RESPONSES_BOOTSTRAP_RECOVERY_CHANNEL_TYPES.has(channelType);

const DEPRECATED_DOUBAO_CODING_PLAN_BASE_URL = 'doubao-coding-plan';

// 支持并且已适配通过接口获取模型列表的渠道类型
const MODEL_FETCHABLE_TYPES = new Set([
  1, 4, 14, 34, 17, 26, 27, 24, 47, 25, 20, 23, 31, 40, 42, 48, 43,
]);

function type2secretPrompt(t, type) {
  // inputs.type === 15 ? '按照如下格式输入：APIKey|SecretKey' : (inputs.type === 18 ? '按照如下格式输入：APPID|APISecret|APIKey' : '请输入渠道对应的鉴权密钥')
  switch (type) {
    case 15:
      return t('按照如下格式输入：APIKey|SecretKey');
    case 18:
      return t('按照如下格式输入：APPID|APISecret|APIKey');
    case 22:
      return t(
        '按照如下格式输入：APIKey-AppId，例如：fastgpt-0sp2gtvfdgyi4k30jwlgwf1i-64f335d84283f05518e9e041',
      );
    case 23:
      return t('按照如下格式输入：AppId|SecretId|SecretKey');
    case 33:
      return t('按照如下格式输入：Ak|Sk|Region');
    case 45:
      return t('请输入渠道对应的鉴权密钥, 豆包语音输入：AppId|AccessToken');
    case 50:
      return t(
        '按照如下格式输入: AccessKey|SecretKey, 如果上游是New API，则直接输ApiKey',
      );
    case 51:
      return t('按照如下格式输入: AccessKey|SecretAccessKey');
    case 57:
      return t(
        '请输入 JSON 格式的 OAuth 凭据（必须包含 access_token 和 account_id）',
      );
    default:
      return t('请输入渠道对应的鉴权密钥');
  }
}

const capabilityTagColor = (data) => {
  const capability = data?.encrypted_reasoning_replay?.capability;
  if (capability === 'supported') {
    return 'green';
  }
  if (capability === 'unsupported') {
    return 'red';
  }
  return 'grey';
};

const EditChannelModal = (props) => {
  const { t } = useTranslation();
  const legacyRouteFieldsReadOnly =
    props.channelRoutingConfig?.strict_writes === true;
  const channelId = props.editingChannel.id;
  const isEdit = channelId !== undefined;
  const [loading, setLoading] = useState(isEdit);
  const isMobile = useIsMobile();
  const handleCancel = () => {
    props.handleClose();
  };
  const originInputs = {
    name: '',
    type: 1,
    key: '',
    openai_organization: '',
    max_input_tokens: 0,
    base_url: '',
    other: '',
    model_mapping: '',
    param_override: '',
    status_code_mapping: '',
    models: [],
    auto_ban: true,
    test_model: '',
    groups: ['default'],
    priority: 0,
    weight: 0,
    max_concurrency: 0,
    tag: '',
    multi_key_mode: 'random',
    // 渠道额外设置的默认值
    force_format: false,
    thinking_to_content: false,
    proxy: '',
    pass_through_body_enabled: false,
    repair_tool_history: false,
    system_prompt: '',
    system_prompt_override: false,
    settings: '',
    // 仅 Vertex: 密钥格式（存入 settings.vertex_key_type）
    vertex_key_type: 'json',
    // 仅 AWS: 密钥格式和区域（存入 settings.aws_key_type 和 settings.aws_region）
    aws_key_type: 'ak_sk',
    // 企业账户设置
    is_enterprise_account: false,
    // 字段透传控制默认值
    allow_service_tier: false,
    disable_store: false, // false = 允许透传（默认开启）
    allow_safety_identifier: false,
    allow_include_obfuscation: false,
    strip_codex_encrypted_context: false,
    codex_folded_sse_enabled: false,
    allow_inference_geo: false,
    allow_speed: false,
    claude_beta_query: false,
    responses_upstream_profile: RESPONSES_UPSTREAM_PROFILE_DEFAULT,
    responses_compact_mode: RESPONSES_COMPACT_MODE_DEFAULT,
    prefer_for_responses_compaction_when_namespace_unsupported:
      RESPONSES_COMPACT_NAMESPACE_UNSUPPORTED_PREFERENCE_DEFAULT,
    responses_compact_auto_fallback_retry_interval_hours:
      RESPONSES_COMPACT_AUTO_FALLBACK_RETRY_INTERVAL_HOURS_DEFAULT,
    responses_remote_compaction_first_data_timeout_seconds:
      RESPONSES_REMOTE_COMPACTION_FIRST_DATA_TIMEOUT_SECONDS_DEFAULT,
    responses_compact_context_fallback:
      RESPONSES_COMPACT_CONTEXT_FALLBACK_DEFAULT,
    responses_compact_summary_model_fallback:
      RESPONSES_COMPACT_SUMMARY_MODEL_FALLBACK_DEFAULT,
    responses_compact_summary_fallback_models:
      RESPONSES_COMPACT_SUMMARY_FALLBACK_MODELS_DEFAULT.join(','),
    responses_stream_bootstrap_recovery_enabled: false,
    upstream_model_update_check_enabled: false,
    upstream_model_update_auto_sync_enabled: false,
    upstream_model_update_last_check_time: 0,
    upstream_model_update_last_detected_models: [],
    upstream_model_update_ignored_models: '',
    request_body_limit_max_bytes: 0,
    max_prompt_tokens: 0,
    claude_usage_cache_scope: CLAUDE_USAGE_CACHE_SCOPE_DEFAULT,
    auxiliary_request_header_policy_enabled: true,
    require_codex_dynamic_header_identity: false,
  };
  const [batch, setBatch] = useState(false);
  const [multiToSingle, setMultiToSingle] = useState(false);
  const [multiKeyMode, setMultiKeyMode] = useState('random');
  const [autoBan, setAutoBan] = useState(true);
  const [inputs, setInputs] = useState(originInputs);
  const [capabilityData, setCapabilityData] = useState(null);
  const [capabilityLoading, setCapabilityLoading] = useState(false);
  const [capabilityClearing, setCapabilityClearing] = useState(false);
  const capabilityPanelEnabled =
    isEdit && props.visible && [1, 3, 57].includes(inputs.type);
  useEffect(() => {
    if (!capabilityPanelEnabled || !channelId) {
      setCapabilityData(null);
      return undefined;
    }
    let canceled = false;
    setCapabilityLoading(true);
    API.get(`/api/channel/${channelId}/capability`)
      .then((res) => {
        if (canceled) {
          return;
        }
        const payload = res?.data;
        setCapabilityData(payload?.success ? payload.data : null);
      })
      .catch(() => {
        if (!canceled) {
          setCapabilityData(null);
        }
      })
      .finally(() => {
        if (!canceled) {
          setCapabilityLoading(false);
        }
      });
    return () => {
      canceled = true;
    };
  }, [capabilityPanelEnabled, channelId]);

  const clearCapabilityObservation = async () => {
    if (!channelId || capabilityClearing) {
      return;
    }
    setCapabilityClearing(true);
    let res;
    try {
      res = await API.delete(
        `/api/channel/${channelId}/capability/observation`,
      );
    } catch (error) {
      // 请求层失败（网络、401、5xx）不抛出来的话，界面会停在"看起来已清除"的假状态。
      showError(t('操作失败'));
      return;
    } finally {
      setCapabilityClearing(false);
    }
    const payload = res?.data;
    if (payload?.success) {
      setCapabilityData(payload.data);
      // 保存渠道时会原样回传表单里的 settings 快照；不清掉快照中的观测证据，
      // 这次保存就会把刚清除的证据写进请求体。后端更新路径以服务端的观测为准，
      // 但表单状态也要同步，否则运营看到的状态与实际不一致。
      setInputs((prev) => {
        if (!prev?.settings) {
          return prev;
        }
        let settings;
        try {
          settings = JSON.parse(prev.settings);
        } catch (error) {
          return prev;
        }
        const registry = settings?.responses_capability_registry;
        if (!registry || typeof registry !== 'object') {
          return prev;
        }
        delete registry.encrypted_replay;
        return { ...prev, settings: JSON.stringify(settings) };
      });
      showSuccess(t('已清除加密推理回放观测'));
    } else {
      showError(payload?.message || t('操作失败'));
    }
  };
  const [originModelOptions, setOriginModelOptions] = useState([]);
  const [modelOptions, setModelOptions] = useState([]);
  const [groupOptions, setGroupOptions] = useState([]);
  const [basicModels, setBasicModels] = useState([]);
  const [fullModels, setFullModels] = useState([]);
  const [modelGroups, setModelGroups] = useState([]);
  const [customModel, setCustomModel] = useState('');
  const [modelSearchValue, setModelSearchValue] = useState('');
  const [modalImageUrl, setModalImageUrl] = useState('');
  const [isModalOpenurl, setIsModalOpenurl] = useState(false);
  const [modelModalVisible, setModelModalVisible] = useState(false);
  const [fetchedModels, setFetchedModels] = useState([]);
  const [modelMappingValueModalVisible, setModelMappingValueModalVisible] =
    useState(false);
  const [modelMappingValueModalModels, setModelMappingValueModalModels] =
    useState([]);
  const [modelMappingValueKey, setModelMappingValueKey] = useState('');
  const [modelMappingValueSelected, setModelMappingValueSelected] =
    useState('');
  const [ollamaModalVisible, setOllamaModalVisible] = useState(false);
  const formApiRef = useRef(null);
  const [vertexKeys, setVertexKeys] = useState([]);
  const [vertexFileList, setVertexFileList] = useState([]);
  const vertexErroredNames = useRef(new Set()); // 避免重复报错
  const [isMultiKeyChannel, setIsMultiKeyChannel] = useState(false);
  const [channelSearchValue, setChannelSearchValue] = useState('');
  const [useManualInput, setUseManualInput] = useState(false); // 是否使用手动输入模式
  const [keyMode, setKeyMode] = useState('append'); // 密钥模式：replace（覆盖）或 append（追加）
  const [isEnterpriseAccount, setIsEnterpriseAccount] = useState(false); // 是否为企业账户
  const [doubaoApiEditUnlocked, setDoubaoApiEditUnlocked] = useState(false); // 豆包渠道自定义 API 地址隐藏入口
  const redirectModelList = useMemo(() => {
    const mapping = inputs.model_mapping;
    if (typeof mapping !== 'string') return [];
    const trimmed = mapping.trim();
    if (!trimmed) return [];
    try {
      const parsed = JSON.parse(trimmed);
      if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
        return [];
      }
      const values = Object.values(parsed)
        .map((value) => (typeof value === 'string' ? value.trim() : undefined))
        .filter((value) => value);
      return Array.from(new Set(values));
    } catch (error) {
      return [];
    }
  }, [inputs.model_mapping]);
  const upstreamDetectedModels = useMemo(
    () =>
      Array.from(
        new Set(
          (inputs.upstream_model_update_last_detected_models || [])
            .map((model) => String(model || '').trim())
            .filter(Boolean),
        ),
      ),
    [inputs.upstream_model_update_last_detected_models],
  );
  const upstreamDetectedModelsPreview = useMemo(
    () =>
      upstreamDetectedModels.slice(0, UPSTREAM_DETECTED_MODEL_PREVIEW_LIMIT),
    [upstreamDetectedModels],
  );
  const upstreamDetectedModelsOmittedCount =
    upstreamDetectedModels.length - upstreamDetectedModelsPreview.length;
  const modelSearchMatchedCount = useMemo(() => {
    const keyword = modelSearchValue.trim();
    if (!keyword) {
      return modelOptions.length;
    }
    return modelOptions.reduce(
      (count, option) => count + (selectFilter(keyword, option) ? 1 : 0),
      0,
    );
  }, [modelOptions, modelSearchValue]);
  const modelSearchHintText = useMemo(() => {
    const keyword = modelSearchValue.trim();
    if (!keyword || modelSearchMatchedCount !== 0) {
      return '';
    }
    return t('未匹配到模型，按回车键可将「{{name}}」作为自定义模型名添加', {
      name: keyword,
    });
  }, [modelSearchMatchedCount, modelSearchValue, t]);
  const paramOverrideMeta = useMemo(() => {
    const raw =
      typeof inputs.param_override === 'string'
        ? inputs.param_override.trim()
        : '';
    if (!raw) {
      return {
        isEmpty: true,
        isValid: true,
        tagLabel: t('未配置'),
        tagColor: 'grey',
        summary: t('不会修改请求体参数'),
        preview: '',
      };
    }
    if (!verifyJSON(raw)) {
      return {
        isEmpty: false,
        isValid: false,
        tagLabel: t('JSON格式错误'),
        tagColor: 'red',
        summary: t('当前参数覆盖不是合法 JSON，需要修正后才能保存'),
        preview: raw,
      };
    }
    try {
      const parsed = JSON.parse(raw);
      const pretty = JSON.stringify(parsed, null, 2);
      if (
        parsed &&
        typeof parsed === 'object' &&
        !Array.isArray(parsed) &&
        Array.isArray(parsed.operations)
      ) {
        const count = parsed.operations.length;
        return {
          isEmpty: false,
          isValid: true,
          tagLabel: t('已配置 {{count}} 条规则', { count }),
          tagColor: 'cyan',
          summary: t('按规则改写请求体或运行期请求头'),
          preview: pretty,
        };
      }
      if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
        const count = Object.keys(parsed).length;
        return {
          isEmpty: false,
          isValid: true,
          tagLabel: t('已配置 {{count}} 个字段', { count }),
          tagColor: 'blue',
          summary: t('按旧格式直接覆盖请求体字段'),
          preview: pretty,
        };
      }
      return {
        isEmpty: false,
        isValid: true,
        tagLabel: t('自定义 JSON'),
        tagColor: 'orange',
        summary: t('使用自定义 JSON 参数覆盖'),
        preview: pretty,
      };
    } catch (error) {
      return {
        isEmpty: false,
        isValid: false,
        tagLabel: t('JSON格式错误'),
        tagColor: 'red',
        summary: t('当前参数覆盖不是合法 JSON，需要修正后才能保存'),
        preview: raw,
      };
    }
  }, [inputs.param_override, t]);
  const statusCodeMappingMeta = useMemo(() => {
    const raw =
      typeof inputs.status_code_mapping === 'string'
        ? inputs.status_code_mapping.trim()
        : '';
    if (!raw) {
      return {
        isEmpty: true,
        isValid: true,
        tagLabel: t('未配置'),
        tagColor: 'grey',
        summary: t('默认按上游原始状态码判断'),
      };
    }
    if (!verifyJSON(raw)) {
      return {
        isEmpty: false,
        isValid: false,
        tagLabel: t('JSON格式错误'),
        tagColor: 'red',
        summary: t('当前错误兼容配置不是合法 JSON，需要修正后才能保存'),
      };
    }
    try {
      const parsed = JSON.parse(raw);
      const count =
        parsed && typeof parsed === 'object' && !Array.isArray(parsed)
          ? Object.keys(parsed).length
          : 0;
      return {
        isEmpty: count === 0,
        isValid: true,
        tagLabel: t('已配置 {{count}} 项', { count }),
        tagColor: count > 0 ? 'blue' : 'grey',
        summary:
          count > 0
            ? t('仅影响本地错误判断和重试选择')
            : t('默认按上游原始状态码判断'),
      };
    } catch (error) {
      return {
        isEmpty: false,
        isValid: false,
        tagLabel: t('JSON格式错误'),
        tagColor: 'red',
        summary: t('当前错误兼容配置不是合法 JSON，需要修正后才能保存'),
      };
    }
  }, [inputs.status_code_mapping, t]);
  const [isIonetChannel, setIsIonetChannel] = useState(false);
  const [ionetMetadata, setIonetMetadata] = useState(null);
  const [codexOAuthModalVisible, setCodexOAuthModalVisible] = useState(false);
  const [codexCredentialRefreshing, setCodexCredentialRefreshing] =
    useState(false);
  const [paramOverrideEditorVisible, setParamOverrideEditorVisible] =
    useState(false);
  const [statusCodeMappingEditorVisible, setStatusCodeMappingEditorVisible] =
    useState(false);
  const [headerProfilesLoading, setHeaderProfilesLoading] = useState(false);
  const [headerProfiles, setHeaderProfiles] = useState([]);
  const [headerProfileEditorVisible, setHeaderProfileEditorVisible] =
    useState(false);
  const [headerProfileEditorProfile, setHeaderProfileEditorProfile] =
    useState(null);
  const [headerProfileEditorSaving, setHeaderProfileEditorSaving] =
    useState(false);
  const [headerProfileDeletingId, setHeaderProfileDeletingId] = useState('');

  // 密钥显示状态
  const [keyDisplayState, setKeyDisplayState] = useState({
    showModal: false,
    keyData: '',
  });

  // 专门的2FA验证状态（用于TwoFactorAuthModal）
  const [show2FAVerifyModal, setShow2FAVerifyModal] = useState(false);
  const [verifyCode, setVerifyCode] = useState('');

  useEffect(() => {
    if (!isEdit) {
      setIsIonetChannel(false);
      setIonetMetadata(null);
    }
  }, [isEdit]);

  const handleOpenIonetDeployment = () => {
    if (!ionetMetadata?.deployment_id) {
      return;
    }
    const targetUrl = `/console/deployment?deployment_id=${ionetMetadata.deployment_id}`;
    window.open(targetUrl, '_blank', 'noopener');
  };
  const [verifyLoading, setVerifyLoading] = useState(false);
  const statusCodeRiskConfirmResolverRef = useRef(null);
  const [statusCodeRiskConfirmVisible, setStatusCodeRiskConfirmVisible] =
    useState(false);
  const [statusCodeRiskDetailItems, setStatusCodeRiskDetailItems] = useState(
    [],
  );

  // 剪贴板连接信息自动检测
  const [clipboardConfig, setClipboardConfig] = useState(null);

  // 高级设置折叠状态
  const [advancedSettingsOpen, setAdvancedSettingsOpen] = useState(false);
  const [requestHeaderAdvancedVisible, setRequestHeaderAdvancedVisible] =
    useState(false);
  const [requestPolicyModalVisible, setRequestPolicyModalVisible] =
    useState(false);
  const [requestPolicyLibraryOpenSignal, setRequestPolicyLibraryOpenSignal] =
    useState(0);
  const [requestPolicyAdvancedKeys, setRequestPolicyAdvancedKeys] = useState(
    [],
  );
  const [requestHeaderAdvancedPanelKeys, setRequestHeaderAdvancedPanelKeys] =
    useState([]);
  const requestPolicyPendingFocusRef = useRef(null);
  const editFocusTimersRef = useRef([]);
  const clearEditFocusTimers = () => {
    editFocusTimersRef.current.forEach((timer) => window.clearTimeout(timer));
    editFocusTimersRef.current = [];
  };
  const scheduleEditFocusTimer = (callback, delay) => {
    const timer = window.setTimeout(() => {
      editFocusTimersRef.current = editFocusTimersRef.current.filter(
        (item) => item !== timer,
      );
      callback();
    }, delay);
    editFocusTimersRef.current.push(timer);
    return timer;
  };
  const [viewportWidth, setViewportWidth] = useState(() => {
    if (typeof window === 'undefined') {
      return MIN_VIEWPORT_FOR_DETACHED_ADVANCED_PANEL;
    }
    return window.innerWidth;
  });
  const formContainerRef = useRef(null);
  const doubaoApiClickCountRef = useRef(0);
  const initialBaseUrlRef = useRef('');

  useEffect(() => {
    if (!props.visible) {
      requestPolicyPendingFocusRef.current = null;
      clearEditFocusTimers();
      clearEditFocusFeedback();
      setRequestHeaderAdvancedVisible(false);
      setRequestPolicyModalVisible(false);
      setRequestPolicyAdvancedKeys([]);
      setRequestHeaderAdvancedPanelKeys([]);
    }
  }, [props.visible]);

  useEffect(
    () => () => {
      requestPolicyPendingFocusRef.current = null;
      clearEditFocusTimers();
      clearEditFocusFeedback();
    },
    [],
  );

  useEffect(() => {
    const focusOptions = requestPolicyPendingFocusRef.current;
    if (!requestPolicyModalVisible || !focusOptions) {
      return;
    }

    waitForEditFocusSection({
      text: focusOptions.text,
      targetName: focusOptions.targetName,
      onReady: () => {
        requestPolicyPendingFocusRef.current = null;
        scheduleEditFocusTimer(() => focusEditSection(focusOptions), 80);
      },
      schedule: scheduleEditFocusTimer,
    });
  }, [requestPolicyAdvancedKeys, requestPolicyModalVisible]);

  const initialModelsRef = useRef([]);
  const initialModelMappingRef = useRef('');
  const initialStatusCodeMappingRef = useRef('');
  const initialResponsesCompactModeRef = useRef(RESPONSES_COMPACT_MODE_DEFAULT);
  const headerProfileStrategy = useMemo(
    () =>
      getHeaderProfileStrategyFromSettings(inputs.settings) || {
        enabled: false,
        mode: 'fixed',
        selectedProfileIds: [],
      },
    [inputs.settings],
  );
  const auxiliaryRequestHeaderPolicyGlobalEnabled =
    props.requestHeaderPolicyAuxiliaryRequestsEnabled !== false;
  const auxiliaryRequestHeaderPolicyEnabled =
    inputs.auxiliary_request_header_policy_enabled !== false;
  const allHeaderProfiles = useMemo(
    () => buildProfileItems(headerProfiles),
    [headerProfiles],
  );
  const selectedHeaderProfileItems = useMemo(
    () =>
      buildSelectedProfileItems(
        headerProfileStrategy.selectedProfileIds,
        headerProfiles,
        headerProfileStrategy.profiles,
      ),
    [
      headerProfileStrategy.selectedProfileIds,
      headerProfileStrategy.profiles,
      headerProfiles,
    ],
  );
  const headerProfilePolicyMeta = useMemo(() => {
    if (!headerProfileStrategy.enabled) {
      return {
        tagLabel: t('请求头未启用'),
        tagColor: 'grey',
        summary: t('未启用客户端模板'),
      };
    }
    const selectedCount = selectedHeaderProfileItems.length;
    if (selectedCount === 0) {
      return {
        tagLabel: t('请求头待选择'),
        tagColor: 'orange',
        summary: t('已启用客户端模板，但还没有选择模板'),
      };
    }
    const modeLabel =
      headerProfileStrategy.mode === 'round_robin'
        ? t('轮询')
        : headerProfileStrategy.mode === 'random'
          ? t('随机')
          : t('固定');
    return {
      tagLabel: t('请求头已配置'),
      tagColor: 'blue',
      summary:
        selectedCount === 1
          ? t('{{mode}}使用 {{name}}', {
              mode: modeLabel,
              name: selectedHeaderProfileItems[0]?.name || t('当前模板'),
            })
          : t('{{mode}}使用 {{count}} 个模板', {
              mode: modeLabel,
              count: selectedCount,
            }),
    };
  }, [headerProfileStrategy, selectedHeaderProfileItems, t]);
  const hasLegacyHeaderOverride =
    typeof inputs.header_override === 'string' &&
    inputs.header_override.trim() !== '';
  const shouldShowHeaderProfileLegacyBanner =
    hasLegacyHeaderOverride &&
    (!headerProfileStrategy.enabled ||
      headerProfileStrategy.selectedProfileIds.length === 0);
  const doubaoCodingPlanDeprecationMessage = t(
    'Doubao Coding Plan 不再允许新增。根据火山方舟文档，Coding 套餐额度仅适用于 AI Coding 产品内调用，不适用于单独 API 调用；在非 AI Coding 产品中使用对应的 Base URL 和 API Key 可能被视为违规，并可能导致订阅停用或账号封禁。',
  );
  const canKeepDeprecatedDoubaoCodingPlan =
    initialBaseUrlRef.current === DEPRECATED_DOUBAO_CODING_PLAN_BASE_URL;
  const doubaoCodingPlanOptionLabel = (
    <Tooltip content={doubaoCodingPlanDeprecationMessage} position='left'>
      <span className='inline-flex items-center gap-2'>
        <span>Doubao Coding Plan</span>
      </span>
    </Tooltip>
  );

  // 使用通用安全验证 Hook
  const {
    isModalVisible,
    verificationMethods,
    verificationState,
    withVerification,
    executeVerification,
    cancelVerification,
    setVerificationCode,
    switchVerificationMethod,
  } = useSecureVerification({
    onSuccess: (result) => {
      // 验证成功后显示密钥
      if (result && result.success && result.data?.key) {
        showSuccess(t('密钥获取成功'));
        setKeyDisplayState({
          showModal: true,
          keyData: result.data.key,
        });
      } else if (result && result.key) {
        // 直接返回了 key（没有包装在 data 中）
        showSuccess(t('密钥获取成功'));
        setKeyDisplayState({
          showModal: true,
          keyData: result.key,
        });
      }
    },
  });

  useEffect(() => {
    if (
      requestHeaderAdvancedVisible ||
      statusCodeMappingEditorVisible ||
      paramOverrideEditorVisible ||
      headerProfileEditorVisible ||
      modelModalVisible ||
      modelMappingValueModalVisible ||
      ollamaModalVisible ||
      codexOAuthModalVisible ||
      isModalVisible ||
      keyDisplayState.showModal ||
      show2FAVerifyModal ||
      statusCodeRiskConfirmVisible
    ) {
      clearEditFocusFeedback();
    }
  }, [
    codexOAuthModalVisible,
    headerProfileEditorVisible,
    isModalVisible,
    keyDisplayState.showModal,
    modelMappingValueModalVisible,
    modelModalVisible,
    ollamaModalVisible,
    paramOverrideEditorVisible,
    requestHeaderAdvancedVisible,
    show2FAVerifyModal,
    statusCodeMappingEditorVisible,
    statusCodeRiskConfirmVisible,
  ]);

  // 重置密钥显示状态
  const resetKeyDisplayState = () => {
    setKeyDisplayState({
      showModal: false,
      keyData: '',
    });
  };

  // 重置2FA验证状态
  const reset2FAVerifyState = () => {
    setShow2FAVerifyModal(false);
    setVerifyCode('');
    setVerifyLoading(false);
  };

  useEffect(() => {
    if (typeof window === 'undefined') {
      return undefined;
    }
    const syncViewportWidth = () => {
      setViewportWidth(window.innerWidth);
    };
    syncViewportWidth();
    window.addEventListener('resize', syncViewportWidth);
    return () => window.removeEventListener('resize', syncViewportWidth);
  }, []);

  const handleApiConfigSecretClick = () => {
    if (inputs.type !== 45) return;
    const next = doubaoApiClickCountRef.current + 1;
    doubaoApiClickCountRef.current = next;
    if (next >= 10) {
      setDoubaoApiEditUnlocked((unlocked) => {
        if (!unlocked) {
          showInfo(t('已解锁豆包自定义 API 地址编辑'));
        }
        return true;
      });
    }
  };

  // 渠道额外设置状态
  const [channelSettings, setChannelSettings] = useState({
    force_format: false,
    thinking_to_content: false,
    proxy: '',
    pass_through_body_enabled: false,
    repair_tool_history: false,
    system_prompt: '',
  });
  const showApiConfigCard = true; // 控制是否显示 API 配置卡片
  const getInitValues = () => ({ ...originInputs });

  // 处理渠道额外设置的更新
  const handleChannelSettingsChange = (key, value) => {
    // 更新内部状态
    setChannelSettings((prev) => ({ ...prev, [key]: value }));

    // 同步更新到表单字段
    if (formApiRef.current) {
      formApiRef.current.setValue(key, value);
    }

    // 同步更新inputs状态
    setInputs((prev) => ({ ...prev, [key]: value }));

    // 生成setting JSON并更新
    const newSettings = { ...channelSettings, [key]: value };
    const settingsJson = JSON.stringify(newSettings);
    handleInputChange('setting', settingsJson);
  };

  const handleChannelOtherSettingsChange = (key, value) => {
    // 更新内部状态
    setChannelSettings((prev) => ({ ...prev, [key]: value }));

    // 同步更新到表单字段
    if (formApiRef.current) {
      formApiRef.current.setValue(key, value);
    }

    // 同步更新inputs状态
    setInputs((prev) => ({ ...prev, [key]: value }));

    // 需要更新settings，是一个json，例如{"azure_responses_version": "preview"}
    let settings = {};
    if (inputs.settings) {
      try {
        settings = JSON.parse(inputs.settings);
      } catch (error) {
        console.error('解析设置失败:', error);
      }
    }
    settings[key] = value;
    const settingsJson = JSON.stringify(settings);
    handleInputChange('settings', settingsJson);
  };

  const handleResponsesUpstreamProfileChange = (value) => {
    const nextProfile = normalizeResponsesUpstreamProfile(
      value === RESPONSES_UPSTREAM_PROFILE_SELECT_DEFAULT ? '' : value,
    );
    const nextMode = getResponsesCompactModeFromSettings({
      responses_compact_mode: inputs.responses_compact_mode,
      responses_upstream_profile: nextProfile,
    });
    setChannelSettings((prev) => ({
      ...prev,
      responses_upstream_profile: nextProfile,
      responses_compact_mode: nextMode,
    }));
    if (formApiRef.current) {
      formApiRef.current.setValue('responses_upstream_profile', nextProfile);
      formApiRef.current.setValue('responses_compact_mode', nextMode);
    }
    setInputs((prev) => ({
      ...prev,
      responses_upstream_profile: nextProfile,
      responses_compact_mode: nextMode,
    }));

    let settings = {};
    if (inputs.settings) {
      try {
        settings = JSON.parse(inputs.settings);
      } catch (error) {
        console.error('解析设置失败:', error);
      }
    }
    if (nextProfile) {
      settings.responses_upstream_profile = nextProfile;
    } else {
      delete settings.responses_upstream_profile;
    }
    settings.responses_compact_mode = nextMode;
    handleInputChange('settings', JSON.stringify(settings));
  };

  const applyHeaderProfileStrategy = (strategy) => {
    const nextValues = applyHeaderProfileStrategyToChannelInputs({
      inputs,
      strategy,
      headerProfiles,
      snapshotProfiles: headerProfileStrategy.profiles,
    });
    handleInputChange('settings', nextValues.settings);
    handleInputChange('param_override', nextValues.param_override);
  };

  const fetchHeaderProfiles = async () => {
    setHeaderProfilesLoading(true);
    try {
      const res = await API.get('/api/user/header_profiles', {
        skipErrorHandler: true,
      });
      const { success, data, message } = res.data;
      if (!success) {
        showError(message || t('加载请求头模板失败'));
        return;
      }
      setHeaderProfiles(Array.isArray(data) ? data : []);
    } catch (error) {
      showError(t('加载请求头模板失败'));
    } finally {
      setHeaderProfilesLoading(false);
    }
  };

  const handleHeaderProfileModeChange = (mode) => {
    applyHeaderProfileStrategy(
      applyHeaderProfileStrategyPatch(
        headerProfileStrategy,
        { enabled: true, mode: mode || 'fixed' },
        headerProfiles,
      ),
    );
  };

  const handleHeaderProfilePassthroughModeChange = (passthroughMode) => {
    applyHeaderProfileStrategy(
      applyHeaderProfileStrategyPatch(
        headerProfileStrategy,
        { passthroughMode },
        headerProfiles,
      ),
    );
  };

  const handleHeaderProfileEnabledChange = (enabled) => {
    applyHeaderProfileStrategy(
      applyHeaderProfileStrategyPatch(
        headerProfileStrategy,
        { enabled },
        headerProfiles,
      ),
    );
  };

  const handleToggleHeaderProfile = (profileId, profile, options = {}) => {
    if (Array.isArray(options?.replaceProfiles)) {
      const replacements = options.replaceProfiles.filter((item) => item?.id);
      if (replacements.length === 0) {
        return;
      }
      const replacementByBaseId = new Map(
        replacements.map((item) => {
          const meta = item.versionMeta || item.version_meta || {};
          return [meta.baseProfileId || meta.base_profile_id || item.id, item];
        }),
      );
      const nextSelectedProfileIds =
        headerProfileStrategy.selectedProfileIds.map((id) => {
          const currentProfile = selectedHeaderProfileItems.find(
            (item) => item.id === id,
          );
          const currentMeta =
            currentProfile?.versionMeta || currentProfile?.version_meta || {};
          const baseId =
            currentMeta.baseProfileId ||
            currentMeta.base_profile_id ||
            String(id || '').split('@')[0];
          return replacementByBaseId.get(baseId)?.id || id;
        });
      const selectedProfileSnapshotMap = new Map(
        selectedHeaderProfileItems
          .filter((item) => item && !item.missing)
          .map((item) => [item.id, item]),
      );
      replacements.forEach((item) => {
        selectedProfileSnapshotMap.set(item.id, item);
      });
      const selectedProfiles = nextSelectedProfileIds
        .map((id) => selectedProfileSnapshotMap.get(id))
        .filter(Boolean);
      applyHeaderProfileStrategy(
        applyHeaderProfileStrategyPatch(
          headerProfileStrategy,
          {
            enabled: true,
            selectedProfileIds: nextSelectedProfileIds,
            profiles: selectedProfiles,
          },
          headerProfiles,
        ),
      );
      return;
    }
    const shouldReplace = options?.replace === true;
    const currentSelectedProfileIds = shouldReplace
      ? headerProfileStrategy.selectedProfileIds
      : removeEquivalentVersionedProfileIds(
          headerProfileStrategy.selectedProfileIds,
          selectedHeaderProfileItems,
          profileId,
          profile,
        );
    const nextSelectedProfileIds = shouldReplace
      ? headerProfileStrategy.mode === 'fixed'
        ? [String(profileId || '').trim()].filter(Boolean)
        : replaceSelectedProfilePreservingOrder({
            selectedProfileIds: currentSelectedProfileIds,
            selectedProfiles: selectedHeaderProfileItems,
            profileId,
            profile,
          })
      : toggleSelectedProfile({
          strategy: headerProfileStrategy.mode,
          selectedProfileIds: currentSelectedProfileIds,
          profileId,
        });
    const selectedProfileSnapshotMap = new Map(
      selectedHeaderProfileItems
        .filter((item) => item && !item.missing)
        .map((item) => [item.id, item]),
    );
    if (profile?.id) {
      selectedProfileSnapshotMap.set(profile.id, profile);
    }
    const selectedProfiles = nextSelectedProfileIds
      .map((id) => selectedProfileSnapshotMap.get(id))
      .filter(Boolean);
    applyHeaderProfileStrategy(
      applyHeaderProfileStrategyPatch(
        headerProfileStrategy,
        {
          enabled: true,
          selectedProfileIds: nextSelectedProfileIds,
          profiles: selectedProfiles,
        },
        headerProfiles,
      ),
    );
  };

  const handleRemoveSelectedHeaderProfile = (profileId) => {
    const nextSelectedProfileIds =
      headerProfileStrategy.selectedProfileIds.filter((id) => id !== profileId);
    applyHeaderProfileStrategy(
      applyHeaderProfileStrategyPatch(
        headerProfileStrategy,
        { enabled: true, selectedProfileIds: nextSelectedProfileIds },
        headerProfiles,
      ),
    );
  };

  const handleClearSelectedHeaderProfiles = () => {
    applyHeaderProfileStrategy(null);
  };

  const closeRequestPolicyModal = () => {
    const currentStrategy = getHeaderProfileStrategyFromSettings(
      inputs.settings,
    );
    const normalizedStrategy =
      disableEmptyHeaderProfileStrategy(currentStrategy);
    if (
      currentStrategy?.enabled === true &&
      normalizedStrategy?.enabled === false
    ) {
      applyHeaderProfileStrategy(normalizedStrategy);
    }
    setRequestPolicyModalVisible(false);
  };

  const handleReorderSelectedHeaderProfiles = (
    sourceId,
    targetId,
    position,
  ) => {
    if (headerProfileStrategy.mode !== 'round_robin') {
      return;
    }
    applyHeaderProfileStrategy(
      applyHeaderProfileStrategyPatch(
        headerProfileStrategy,
        {
          enabled: true,
          selectedProfileIds: reorderSelectedProfileIds(
            headerProfileStrategy.selectedProfileIds,
            sourceId,
            targetId,
            position,
          ),
        },
        headerProfiles,
      ),
    );
  };

  const openHeaderProfileEditor = (profile = null) => {
    setHeaderProfileEditorProfile(profile);
    setHeaderProfileEditorVisible(true);
  };

  const closeHeaderProfileEditor = () => {
    setHeaderProfileEditorVisible(false);
    setHeaderProfileEditorProfile(null);
  };

  const handleImportLegacyHeaderOverride = () => {
    const legacyDraft = createLegacyHeaderProfileDraft(inputs.header_override);
    if (!legacyDraft) {
      showError(t('旧请求头覆盖不是合法的 JSON 对象，无法导入'));
      return;
    }
    openHeaderProfileEditor(legacyDraft);
  };

  const handleSaveHeaderProfile = async (profileDraft) => {
    setHeaderProfileEditorSaving(true);
    try {
      const isLegacyImport =
        headerProfileEditorProfile?.source === 'legacy_header_override';
      const requestBody = {
        name: profileDraft.name,
        category: profileDraft.category,
        headers: profileDraft.headers,
        description: profileDraft.description || '',
      };
      const request = profileDraft.id
        ? API.put(`/api/user/header_profiles/${profileDraft.id}`, requestBody, {
            skipErrorHandler: true,
          })
        : API.post('/api/user/header_profiles', requestBody, {
            skipErrorHandler: true,
          });
      const res = await request;
      const { success, message, data } = res.data;
      if (!success) {
        showError(message || t('保存请求头模板失败'));
        return;
      }
      const savedProfileId = String(
        data?.id || data?.key || profileDraft.id || '',
      ).trim();
      if (isLegacyImport && savedProfileId) {
        applyHeaderProfileStrategy({
          enabled: true,
          mode: 'fixed',
          selectedProfileIds: [savedProfileId],
        });
        showSuccess(t('请求头模板已导入并应用到当前渠道'));
      } else {
        showSuccess(
          profileDraft.id ? t('请求头模板已更新') : t('请求头模板已创建'),
        );
      }
      closeHeaderProfileEditor();
      await fetchHeaderProfiles();
    } catch (error) {
      showError(t('保存请求头模板失败'));
    } finally {
      setHeaderProfileEditorSaving(false);
    }
  };

  const handleDeleteHeaderProfile = (profile) => {
    Modal.confirm({
      title: t('删除请求头模板'),
      content: t('确认删除请求头模板「{{name}}」吗？', {
        name: profile.name,
      }),
      onOk: async () => {
        setHeaderProfileDeletingId(profile.id);
        try {
          const res = await API.delete(
            `/api/user/header_profiles/${profile.id}`,
            {
              skipErrorHandler: true,
            },
          );
          const { success, message } = res.data;
          if (!success) {
            showError(message || t('删除请求头模板失败'));
            return;
          }
          showSuccess(t('请求头模板已删除'));
          if (headerProfileStrategy.selectedProfileIds.includes(profile.id)) {
            const nextSelectedProfileIds =
              headerProfileStrategy.selectedProfileIds.filter(
                (id) => id !== profile.id,
              );
            applyHeaderProfileStrategy(
              applyHeaderProfileStrategyPatch(
                headerProfileStrategy,
                {
                  enabled: headerProfileStrategy.enabled,
                  selectedProfileIds: nextSelectedProfileIds,
                },
                headerProfiles,
              ),
            );
          }
          await fetchHeaderProfiles();
        } catch (error) {
          showError(t('删除请求头模板失败'));
        } finally {
          setHeaderProfileDeletingId('');
        }
      },
    });
  };

  const applyClipboardConfig = (config) => {
    if (!config) return;
    setInputs((prev) => ({
      ...prev,
      key: config.key,
      base_url: config.url,
    }));
    if (formApiRef.current) {
      formApiRef.current.setValue('key', config.key);
      formApiRef.current.setValue('base_url', config.url);
    }
    setClipboardConfig(null);
    showSuccess(t('连接信息已填入'));
  };

  const pasteFromClipboard = async () => {
    if (!navigator?.clipboard?.readText) {
      showError(t('无法读取剪贴板'));
      return;
    }
    try {
      const text = await navigator.clipboard.readText();
      const parsed = parseChannelConnectionString(text);
      if (parsed) {
        applyClipboardConfig(parsed);
      } else {
        showInfo(t('剪贴板中未检测到连接信息'));
      }
    } catch {
      showError(t('无法读取剪贴板'));
    }
  };

  const isIonetLocked = isIonetChannel && isEdit;

  const handleInputChange = (name, value) => {
    if (
      isIonetChannel &&
      isEdit &&
      ['type', 'key', 'base_url'].includes(name)
    ) {
      return;
    }
    if (name === 'models' && Array.isArray(value)) {
      value = Array.from(new Set(value.map((m) => (m || '').trim())));
    }

    if (name === 'base_url' && value.endsWith('/v1')) {
      Modal.confirm({
        title: t('警告'),
        content: t(
          '不需要在末尾加/v1，New API会自动处理，添加后可能导致请求失败，是否继续？',
        ),
        onOk: () => {
          if (formApiRef.current) {
            formApiRef.current.setValue(name, value);
          }
          setInputs((inputs) => ({ ...inputs, [name]: value }));
        },
        onCancel: () => {
          if (formApiRef.current) {
            formApiRef.current.setValue(name, inputs[name] || '');
          }
        },
      });
      return;
    }
    if (formApiRef.current) {
      formApiRef.current.setValue(name, value);
    }
    setInputs((inputs) => ({ ...inputs, [name]: value }));
    if (name === 'type') {
      let localModels = [];
      switch (value) {
        case 2:
          localModels = [
            'mj_imagine',
            'mj_variation',
            'mj_reroll',
            'mj_blend',
            'mj_upscale',
            'mj_describe',
            'mj_uploads',
          ];
          break;
        case 5:
          localModels = [
            'swap_face',
            'mj_imagine',
            'mj_video',
            'mj_edits',
            'mj_variation',
            'mj_reroll',
            'mj_blend',
            'mj_upscale',
            'mj_describe',
            'mj_zoom',
            'mj_shorten',
            'mj_modal',
            'mj_inpaint',
            'mj_custom_zoom',
            'mj_high_variation',
            'mj_low_variation',
            'mj_pan',
            'mj_uploads',
          ];
          break;
        case 36:
          localModels = ['suno_music', 'suno_lyrics'];
          break;
        case 45:
          localModels = getChannelModels(value);
          setInputs((prevInputs) => ({
            ...prevInputs,
            base_url: 'https://ark.cn-beijing.volces.com',
          }));
          break;
        default:
          localModels = getChannelModels(value);
          break;
      }
      if (inputs.models.length === 0) {
        setInputs((inputs) => ({ ...inputs, models: localModels }));
      }
      setBasicModels(localModels);

      // 重置手动输入模式状态
      setUseManualInput(false);

      if (value === 57) {
        setBatch(false);
        setMultiToSingle(false);
        setMultiKeyMode('random');
        setVertexKeys([]);
        setVertexFileList([]);
        if (formApiRef.current) {
          formApiRef.current.setValue('vertex_files', []);
        }
        setInputs((prev) => ({ ...prev, vertex_files: [] }));
      }
    }
    //setAutoBan
  };

  const formatJsonField = (fieldName) => {
    const rawValue = (inputs?.[fieldName] ?? '').trim();
    if (!rawValue) return;

    try {
      const parsed = JSON.parse(rawValue);
      handleInputChange(fieldName, JSON.stringify(parsed, null, 2));
    } catch (error) {
      showError(`${t('JSON格式错误')}: ${error.message}`);
    }
  };

  const formatUnixTime = (timestamp) => {
    const value = Number(timestamp || 0);
    if (!value) {
      return t('暂无');
    }
    return new Date(value * 1000).toLocaleString();
  };

  const copyParamOverrideJson = async () => {
    const raw =
      typeof inputs.param_override === 'string'
        ? inputs.param_override.trim()
        : '';
    if (!raw) {
      showInfo(t('暂无可复制 JSON'));
      return;
    }

    let content = raw;
    if (verifyJSON(raw)) {
      try {
        content = JSON.stringify(JSON.parse(raw), null, 2);
      } catch (error) {
        content = raw;
      }
    }

    const ok = await copy(content);
    if (ok) {
      showSuccess(t('参数覆盖 JSON 已复制'));
    } else {
      showError(t('复制失败'));
    }
  };

  const clearParamOverride = () => {
    handleInputChange(
      'param_override',
      clearParamOverridePreservingUserAgentPassHeaders(inputs.param_override),
    );
  };

  const loadChannel = async () => {
    setLoading(true);
    let res = await API.get(`/api/channel/${channelId}`);
    if (res === undefined) {
      setLoading(false);
      return;
    }
    const { success, message, data } = res.data;
    if (success) {
      if (data.models === '') {
        data.models = [];
      } else {
        data.models = data.models.split(',');
      }
      if (data.group === '') {
        data.groups = [];
      } else {
        data.groups = data.group.split(',');
      }
      if (data.model_mapping !== '') {
        data.model_mapping = JSON.stringify(
          JSON.parse(data.model_mapping),
          null,
          2,
        );
      }
      const chInfo = data.channel_info || {};
      const isMulti = chInfo.is_multi_key === true;
      setIsMultiKeyChannel(isMulti);
      if (isMulti) {
        setBatch(true);
        setMultiToSingle(true);
        const modeVal = chInfo.multi_key_mode || 'random';
        setMultiKeyMode(modeVal);
        data.multi_key_mode = modeVal;
      } else {
        setBatch(false);
        setMultiToSingle(false);
      }
      // 解析渠道额外设置并合并到data中
      if (data.setting) {
        try {
          const parsedSettings = JSON.parse(data.setting);
          data.force_format = parsedSettings.force_format || false;
          data.thinking_to_content =
            parsedSettings.thinking_to_content || false;
          data.proxy = parsedSettings.proxy || '';
          data.pass_through_body_enabled =
            parsedSettings.pass_through_body_enabled || false;
          data.repair_tool_history =
            parsedSettings.repair_tool_history || false;
          data.system_prompt = parsedSettings.system_prompt || '';
          data.system_prompt_override =
            parsedSettings.system_prompt_override || false;
        } catch (error) {
          console.error('解析渠道设置失败:', error);
          data.force_format = false;
          data.thinking_to_content = false;
          data.proxy = '';
          data.pass_through_body_enabled = false;
          data.repair_tool_history = false;
          data.system_prompt = '';
          data.system_prompt_override = false;
        }
      } else {
        data.force_format = false;
        data.thinking_to_content = false;
        data.proxy = '';
        data.pass_through_body_enabled = false;
        data.repair_tool_history = false;
        data.system_prompt = '';
        data.system_prompt_override = false;
      }

      if (data.settings) {
        try {
          const parsedSettings = JSON.parse(data.settings);
          data.azure_responses_version =
            parsedSettings.azure_responses_version || '';
          // 读取 Vertex 密钥格式
          data.vertex_key_type = parsedSettings.vertex_key_type || 'json';
          // 读取 AWS 密钥格式和区域
          data.aws_key_type = parsedSettings.aws_key_type || 'ak_sk';
          // 读取企业账户设置
          data.is_enterprise_account =
            parsedSettings.openrouter_enterprise === true;
          // 读取字段透传控制设置
          data.allow_service_tier = parsedSettings.allow_service_tier || false;
          data.disable_store = parsedSettings.disable_store || false;
          data.allow_safety_identifier =
            parsedSettings.allow_safety_identifier || false;
          data.allow_include_obfuscation =
            parsedSettings.allow_include_obfuscation || false;
          data.strip_codex_encrypted_context =
            parsedSettings.strip_codex_encrypted_context === true;
          data.codex_folded_sse_enabled =
            data.type === 57 &&
            parsedSettings.codex_folded_sse_enabled === true;
          data.allow_inference_geo =
            parsedSettings.allow_inference_geo || false;
          data.allow_speed = parsedSettings.allow_speed || false;
          data.claude_beta_query = parsedSettings.claude_beta_query || false;
          data.responses_upstream_profile = normalizeResponsesUpstreamProfile(
            parsedSettings.responses_upstream_profile,
          );
          data.responses_compact_mode = getResponsesCompactModeFromSettings({
            responses_compact_mode: parsedSettings.responses_compact_mode,
            responses_upstream_profile: data.responses_upstream_profile,
          });
          data.prefer_for_responses_compaction_when_namespace_unsupported =
            normalizeResponsesCompactNamespaceUnsupportedPreference(
              parsedSettings.prefer_for_responses_compaction_when_namespace_unsupported,
            );
          data.responses_compact_auto_fallback_retry_interval_hours =
            normalizeResponsesCompactAutoFallbackRetryIntervalHours(
              parsedSettings.responses_compact_auto_fallback_retry_interval_hours,
            );
          data.responses_remote_compaction_first_data_timeout_seconds =
            normalizeResponsesRemoteCompactionFirstDataTimeoutSeconds(
              parsedSettings.responses_remote_compaction_first_data_timeout_seconds,
            );
          data.responses_compact_context_fallback =
            parsedSettings.responses_compact_context_fallback !== false;
          data.responses_compact_summary_model_fallback =
            parsedSettings.responses_compact_summary_model_fallback !== false;
          data.responses_compact_summary_fallback_models =
            normalizeResponsesCompactSummaryFallbackModels(
              parsedSettings.responses_compact_summary_fallback_models,
            ).join(',');
          data.responses_stream_bootstrap_recovery_enabled =
            parsedSettings.responses_stream_bootstrap_recovery_enabled === true;
          data.upstream_model_update_check_enabled =
            parsedSettings.upstream_model_update_check_enabled === true;
          data.upstream_model_update_auto_sync_enabled =
            parsedSettings.upstream_model_update_auto_sync_enabled === true;
          data.upstream_model_update_last_check_time =
            Number(parsedSettings.upstream_model_update_last_check_time) || 0;
          data.upstream_model_update_last_detected_models = Array.isArray(
            parsedSettings.upstream_model_update_last_detected_models,
          )
            ? parsedSettings.upstream_model_update_last_detected_models
            : [];
          data.upstream_model_update_ignored_models = Array.isArray(
            parsedSettings.upstream_model_update_ignored_models,
          )
            ? parsedSettings.upstream_model_update_ignored_models.join(',')
            : '';
          const requestBodyLimit = parsedSettings.request_body_limit;
          data.request_body_limit_max_bytes =
            requestBodyLimit &&
            typeof requestBodyLimit === 'object' &&
            Number.isFinite(Number(requestBodyLimit.max_bytes))
              ? Math.max(0, Math.trunc(Number(requestBodyLimit.max_bytes)))
              : 0;
          data.max_prompt_tokens = Math.max(
            0,
            Math.trunc(Number(parsedSettings.max_prompt_tokens || 0)) || 0,
          );
          data.claude_usage_cache_scope = normalizeClaudeUsageCacheScope(
            parsedSettings.claude_usage_cache_scope,
          );
          data.auxiliary_request_header_policy_enabled =
            parsedSettings.auxiliary_request_header_policy_enabled !== false;
          data.require_codex_dynamic_header_identity =
            parsedSettings.require_codex_dynamic_header_identity === true;
        } catch (error) {
          console.error('解析其他设置失败:', error);
          data.azure_responses_version = '';
          data.region = '';
          data.vertex_key_type = 'json';
          data.aws_key_type = 'ak_sk';
          data.is_enterprise_account = false;
          data.allow_service_tier = false;
          data.disable_store = false;
          data.allow_safety_identifier = false;
          data.allow_include_obfuscation = false;
          data.strip_codex_encrypted_context = false;
          data.codex_folded_sse_enabled = false;
          data.allow_inference_geo = false;
          data.allow_speed = false;
          data.claude_beta_query = false;
          data.responses_upstream_profile = RESPONSES_UPSTREAM_PROFILE_DEFAULT;
          data.responses_compact_mode = RESPONSES_COMPACT_MODE_DEFAULT;
          data.prefer_for_responses_compaction_when_namespace_unsupported =
            RESPONSES_COMPACT_NAMESPACE_UNSUPPORTED_PREFERENCE_DEFAULT;
          data.responses_compact_auto_fallback_retry_interval_hours =
            RESPONSES_COMPACT_AUTO_FALLBACK_RETRY_INTERVAL_HOURS_DEFAULT;
          data.responses_remote_compaction_first_data_timeout_seconds =
            RESPONSES_REMOTE_COMPACTION_FIRST_DATA_TIMEOUT_SECONDS_DEFAULT;
          data.responses_compact_context_fallback =
            RESPONSES_COMPACT_CONTEXT_FALLBACK_DEFAULT;
          data.responses_compact_summary_model_fallback =
            RESPONSES_COMPACT_SUMMARY_MODEL_FALLBACK_DEFAULT;
          data.responses_compact_summary_fallback_models =
            RESPONSES_COMPACT_SUMMARY_FALLBACK_MODELS_DEFAULT.join(',');
          data.responses_stream_bootstrap_recovery_enabled = false;
          data.upstream_model_update_check_enabled = false;
          data.upstream_model_update_auto_sync_enabled = false;
          data.upstream_model_update_last_check_time = 0;
          data.upstream_model_update_last_detected_models = [];
          data.upstream_model_update_ignored_models = '';
          data.request_body_limit_max_bytes = 0;
          data.max_prompt_tokens = 0;
          data.claude_usage_cache_scope = CLAUDE_USAGE_CACHE_SCOPE_DEFAULT;
          data.auxiliary_request_header_policy_enabled = true;
        }
      } else {
        // 兼容历史数据：老渠道没有 settings 时，默认按 json 展示
        data.vertex_key_type = 'json';
        data.aws_key_type = 'ak_sk';
        data.is_enterprise_account = false;
        data.allow_service_tier = false;
        data.disable_store = false;
        data.allow_safety_identifier = false;
        data.allow_include_obfuscation = false;
        data.strip_codex_encrypted_context = false;
        data.codex_folded_sse_enabled = false;
        data.allow_inference_geo = false;
        data.allow_speed = false;
        data.claude_beta_query = false;
        data.responses_upstream_profile = RESPONSES_UPSTREAM_PROFILE_DEFAULT;
        data.responses_compact_mode = RESPONSES_COMPACT_MODE_DEFAULT;
        data.prefer_for_responses_compaction_when_namespace_unsupported =
          RESPONSES_COMPACT_NAMESPACE_UNSUPPORTED_PREFERENCE_DEFAULT;
        data.responses_compact_auto_fallback_retry_interval_hours =
          RESPONSES_COMPACT_AUTO_FALLBACK_RETRY_INTERVAL_HOURS_DEFAULT;
        data.responses_remote_compaction_first_data_timeout_seconds =
          RESPONSES_REMOTE_COMPACTION_FIRST_DATA_TIMEOUT_SECONDS_DEFAULT;
        data.responses_compact_context_fallback =
          RESPONSES_COMPACT_CONTEXT_FALLBACK_DEFAULT;
        data.responses_compact_summary_model_fallback =
          RESPONSES_COMPACT_SUMMARY_MODEL_FALLBACK_DEFAULT;
        data.responses_compact_summary_fallback_models =
          RESPONSES_COMPACT_SUMMARY_FALLBACK_MODELS_DEFAULT.join(',');
        data.responses_stream_bootstrap_recovery_enabled = false;
        data.upstream_model_update_check_enabled = false;
        data.upstream_model_update_auto_sync_enabled = false;
        data.upstream_model_update_last_check_time = 0;
        data.upstream_model_update_last_detected_models = [];
        data.upstream_model_update_ignored_models = '';
        data.request_body_limit_max_bytes = 0;
        data.max_prompt_tokens = 0;
        data.claude_usage_cache_scope = CLAUDE_USAGE_CACHE_SCOPE_DEFAULT;
        data.auxiliary_request_header_policy_enabled = true;
      }

      if (
        data.type === 45 &&
        (!data.base_url ||
          (typeof data.base_url === 'string' && data.base_url.trim() === ''))
      ) {
        data.base_url = 'https://ark.cn-beijing.volces.com';
      }

      const autoBanEnabled = data.auto_ban !== 0;
      data.auto_ban = autoBanEnabled;
      const parsedMaxConcurrency = Number(data.max_concurrency);
      data.max_concurrency = Number.isFinite(parsedMaxConcurrency)
        ? Math.max(0, Math.trunc(parsedMaxConcurrency))
        : 0;

      initialBaseUrlRef.current = data.base_url || '';
      setInputs(data);
      if (formApiRef.current) {
        formApiRef.current.setValues(data);
      }
      setAutoBan(autoBanEnabled);
      // 同步企业账户状态
      setIsEnterpriseAccount(data.is_enterprise_account || false);
      setBasicModels(getChannelModels(data.type));
      // 同步更新channelSettings状态显示
      setChannelSettings({
        force_format: data.force_format,
        thinking_to_content: data.thinking_to_content,
        proxy: data.proxy,
        pass_through_body_enabled: data.pass_through_body_enabled,
        repair_tool_history: data.repair_tool_history || false,
        system_prompt: data.system_prompt,
        system_prompt_override: data.system_prompt_override || false,
      });
      initialModelsRef.current = (data.models || [])
        .map((model) => (model || '').trim())
        .filter(Boolean);
      initialModelMappingRef.current = data.model_mapping || '';
      initialStatusCodeMappingRef.current = data.status_code_mapping || '';
      initialResponsesCompactModeRef.current = data.responses_compact_mode;

      let parsedIonet = null;
      if (data.other_info) {
        try {
          const maybeMeta = JSON.parse(data.other_info);
          if (
            maybeMeta &&
            typeof maybeMeta === 'object' &&
            maybeMeta.source === 'ionet'
          ) {
            parsedIonet = maybeMeta;
          }
        } catch (error) {
          // ignore parse error
        }
      }
      const managedByIonet = !!parsedIonet;
      setIsIonetChannel(managedByIonet);
      setIonetMetadata(parsedIonet);
      const currentHeaderProfileStrategy = getHeaderProfileStrategyFromSettings(
        data.settings,
      );
      const hasHeaderProfileStrategy =
        !!currentHeaderProfileStrategy &&
        (currentHeaderProfileStrategy.enabled ||
          currentHeaderProfileStrategy.selectedProfileIds.length > 0);

      // Smart expand: auto-open advanced settings if any advanced field has a value
      const hasAdvancedValues =
        (data.model_mapping && data.model_mapping.trim()) ||
        (data.param_override && data.param_override.trim()) ||
        (data.status_code_mapping && data.status_code_mapping.trim()) ||
        (data.header_override && data.header_override.trim()) ||
        hasHeaderProfileStrategy ||
        (data.tag && data.tag.trim()) ||
        (data.remark && data.remark.trim()) ||
        (data.priority && data.priority !== 0) ||
        (data.weight && data.weight !== 0) ||
        (data.proxy && data.proxy.trim()) ||
        (data.system_prompt && data.system_prompt.trim()) ||
        data.thinking_to_content ||
        data.pass_through_body_enabled ||
        data.repair_tool_history ||
        data.force_format ||
        data.claude_beta_query ||
        data.system_prompt_override ||
        data.strip_codex_encrypted_context ||
        (data.request_body_limit_max_bytes &&
          data.request_body_limit_max_bytes > 0) ||
        (data.max_prompt_tokens && data.max_prompt_tokens > 0) ||
        (data.type === 57 && data.codex_folded_sse_enabled);
      if (hasAdvancedValues) {
        setAdvancedSettingsOpen(true);
      }
    } else {
      showError(message);
    }
    setLoading(false);
  };

  const fetchUpstreamModelList = async (name, options = {}) => {
    const silent = !!options.silent;
    // if (inputs['type'] !== 1) {
    //   showError(t('仅支持 OpenAI 接口格式'));
    //   return;
    // }
    setLoading(true);
    const models = [];
    let err = false;

    if (isEdit) {
      // 如果是编辑模式，使用已有的 channelId 获取模型列表
      const res = await API.get('/api/channel/fetch_models/' + channelId, {
        skipErrorHandler: true,
      });
      if (res && res.data && res.data.success) {
        models.push(...res.data.data);
      } else {
        err = true;
      }
    } else {
      // 如果是新建模式，通过后端代理获取模型列表
      if (!inputs?.['key']) {
        showError(t('请填写密钥'));
        err = true;
      } else {
        try {
          const res = await API.post(
            '/api/channel/fetch_models',
            {
              base_url: inputs['base_url'],
              type: inputs['type'],
              key: inputs['key'],
            },
            { skipErrorHandler: true },
          );

          if (res && res.data && res.data.success) {
            models.push(...res.data.data);
          } else {
            err = true;
          }
        } catch (error) {
          console.error('Error fetching models:', error);
          err = true;
        }
      }
    }

    if (!err) {
      const uniqueModels = Array.from(new Set(models));
      setFetchedModels(uniqueModels);
      if (!silent) {
        setModelModalVisible(true);
      }
      setLoading(false);
      return uniqueModels;
    } else {
      showError(t('获取模型列表失败'));
    }
    setLoading(false);
    return null;
  };

  const openModelMappingValueModal = async ({ pairKey, value }) => {
    const mappingKey = String(pairKey ?? '').trim();
    if (!mappingKey) return;

    if (!MODEL_FETCHABLE_CHANNEL_TYPES.has(inputs.type)) {
      return;
    }

    let modelsToUse = fetchedModels;
    if (!Array.isArray(modelsToUse) || modelsToUse.length === 0) {
      const fetched = await fetchUpstreamModelList('models', { silent: true });
      if (Array.isArray(fetched)) {
        modelsToUse = fetched;
      }
    }

    if (!Array.isArray(modelsToUse) || modelsToUse.length === 0) {
      showInfo(t('暂无模型'));
      return;
    }

    const normalizedModelsToUse = Array.from(
      new Set(
        modelsToUse.map((model) => String(model ?? '').trim()).filter(Boolean),
      ),
    );
    const currentValue = String(value ?? '').trim();

    setModelMappingValueModalModels(normalizedModelsToUse);
    setModelMappingValueKey(mappingKey);
    setModelMappingValueSelected(
      normalizedModelsToUse.includes(currentValue) ? currentValue : '',
    );
    setModelMappingValueModalVisible(true);
  };

  const fetchModels = async () => {
    try {
      let res = await API.get(`/api/channel/models`);
      const localModelOptions = res.data.data.map((model) => {
        const id = (model.id || '').trim();
        return {
          key: id,
          label: id,
          value: id,
        };
      });
      setOriginModelOptions(localModelOptions);
      setFullModels(res.data.data.map((model) => model.id));
      setBasicModels(
        res.data.data
          .filter((model) => {
            return model.id.startsWith('gpt-') || model.id.startsWith('text-');
          })
          .map((model) => model.id),
      );
    } catch (error) {
      showError(error.message);
    }
  };

  const fetchGroups = async () => {
    try {
      let res = await API.get(`/api/group/`);
      if (res === undefined) {
        return;
      }
      setGroupOptions(
        res.data.data.map((group) => ({
          label: group,
          value: group,
        })),
      );
    } catch (error) {
      showError(error.message);
    }
  };

  const fetchModelGroups = async () => {
    try {
      const res = await API.get('/api/prefill_group/?type=model');
      if (res?.data?.success) {
        setModelGroups(res.data.data || []);
      }
    } catch (error) {
      // ignore
    }
  };

  // 查看渠道密钥（透明验证）
  const handleShow2FAModal = async () => {
    try {
      // 使用 withVerification 包装，会自动处理需要验证的情况
      const result = await withVerification(
        createApiCalls.viewChannelKey(channelId),
        {
          title: t('查看渠道密钥'),
          description: t('为了保护账户安全，请验证您的身份。'),
          preferredMethod: 'passkey', // 优先使用 Passkey
        },
      );

      // 如果直接返回了结果（已验证），显示密钥
      if (result && result.success && result.data?.key) {
        showSuccess(t('密钥获取成功'));
        setKeyDisplayState({
          showModal: true,
          keyData: result.data.key,
        });
      }
    } catch (error) {
      console.error('Failed to view channel key:', error);
      showError(error.message || t('获取密钥失败'));
    }
  };

  const handleCodexOAuthGenerated = (key) => {
    handleInputChange('key', key);
    formatJsonField('key');
  };

  const handleRefreshCodexCredential = async () => {
    if (!isEdit) return;

    setCodexCredentialRefreshing(true);
    try {
      const res = await API.post(
        `/api/channel/${channelId}/codex/refresh`,
        {},
        { skipErrorHandler: true },
      );
      if (!res?.data?.success) {
        throw new Error(res?.data?.message || 'Failed to refresh credential');
      }
      showSuccess(t('凭证已刷新'));
    } catch (error) {
      showError(error.message || t('刷新失败'));
    } finally {
      setCodexCredentialRefreshing(false);
    }
  };

  useEffect(() => {
    if (inputs.type !== 45) {
      doubaoApiClickCountRef.current = 0;
      setDoubaoApiEditUnlocked(false);
    }
  }, [inputs.type]);

  useEffect(() => {
    const modelMap = new Map();

    originModelOptions.forEach((option) => {
      const v = (option.value || '').trim();
      if (!modelMap.has(v)) {
        modelMap.set(v, option);
      }
    });

    inputs.models.forEach((model) => {
      const v = (model || '').trim();
      if (!modelMap.has(v)) {
        modelMap.set(v, {
          key: v,
          label: v,
          value: v,
        });
      }
    });

    const categories = getModelCategories(t);
    const optionsWithIcon = Array.from(modelMap.values()).map((opt) => {
      const modelName = opt.value;
      let icon = null;
      for (const [key, category] of Object.entries(categories)) {
        if (key !== 'all' && category.filter({ model_name: modelName })) {
          icon = category.icon;
          break;
        }
      }
      return {
        ...opt,
        label: (
          <span className='flex items-center gap-1'>
            {icon}
            {modelName}
          </span>
        ),
      };
    });

    setModelOptions(optionsWithIcon);
  }, [originModelOptions, inputs.models, t]);

  useEffect(() => {
    fetchModels().then();
    fetchGroups().then();
    if (!isEdit) {
      initialBaseUrlRef.current = '';
      setInputs(originInputs);
      if (formApiRef.current) {
        formApiRef.current.setValues(originInputs);
      }
      let localModels = getChannelModels(inputs.type);
      setBasicModels(localModels);
      setInputs((inputs) => ({ ...inputs, models: localModels }));
    }
  }, [props.editingChannel.id]);

  useEffect(() => {
    if (formApiRef.current) {
      formApiRef.current.setValues(inputs);
    }
  }, [inputs]);

  useEffect(() => {
    setModelSearchValue('');
    if (props.visible) {
      fetchHeaderProfiles().then();
      if (isEdit) {
        loadChannel();
      } else {
        formApiRef.current?.setValues(getInitValues());
        try {
          navigator?.clipboard
            ?.readText()
            ?.then((text) => {
              const parsed = parseChannelConnectionString(text);
              if (parsed) {
                setClipboardConfig(parsed);
              }
            })
            .catch(() => {});
        } catch {}
      }
      fetchModelGroups();
      // 重置手动输入模式状态
      setUseManualInput(false);
      // 编辑模式下恢复用户偏好，创建模式一律折叠
      setAdvancedSettingsOpen(
        isEdit &&
          localStorage.getItem(ADVANCED_SETTINGS_EXPANDED_KEY) === 'true',
      );
    } else {
      // 统一的模态框关闭重置逻辑
      resetModalState();
    }
  }, [props.visible, channelId]);

  useEffect(() => {
    if (!isEdit) {
      initialModelsRef.current = [];
      initialModelMappingRef.current = '';
      initialStatusCodeMappingRef.current = '';
      initialResponsesCompactModeRef.current = RESPONSES_COMPACT_MODE_DEFAULT;
    }
  }, [isEdit, props.visible]);

  useEffect(() => {
    return () => {
      if (statusCodeRiskConfirmResolverRef.current) {
        statusCodeRiskConfirmResolverRef.current(false);
        statusCodeRiskConfirmResolverRef.current = null;
      }
    };
  }, []);

  // 统一的模态框重置函数
  const resetModalState = () => {
    resolveStatusCodeRiskConfirm(false);
    formApiRef.current?.reset();
    // 重置渠道设置状态
    setChannelSettings({
      force_format: false,
      thinking_to_content: false,
      proxy: '',
      pass_through_body_enabled: false,
      repair_tool_history: false,
      system_prompt: '',
      system_prompt_override: false,
    });
    // 重置密钥模式状态
    setKeyMode('append');
    // 重置企业账户状态
    setIsEnterpriseAccount(false);
    // 重置豆包隐藏入口状态
    setDoubaoApiEditUnlocked(false);
    doubaoApiClickCountRef.current = 0;
    setModelSearchValue('');
    // 重置高级设置折叠状态
    setAdvancedSettingsOpen(false);
    // 清空表单中的key_mode字段
    if (formApiRef.current) {
      formApiRef.current.setValue('key_mode', undefined);
    }
    // 重置本地输入，避免下次打开残留上一次的 JSON 字段值
    setInputs(getInitValues());
    setHeaderProfiles([]);
    setHeaderProfilesLoading(false);
    setHeaderProfileDeletingId('');
    closeHeaderProfileEditor();
    // 重置密钥显示状态
    resetKeyDisplayState();
    // 重置剪贴板检测状态
    setClipboardConfig(null);
  };

  const handleVertexUploadChange = ({ fileList }) => {
    vertexErroredNames.current.clear();
    (async () => {
      let validFiles = [];
      let keys = [];
      const errorNames = [];
      for (const item of fileList) {
        const fileObj = item.fileInstance;
        if (!fileObj) continue;
        try {
          const txt = await fileObj.text();
          keys.push(JSON.parse(txt));
          validFiles.push(item);
        } catch (err) {
          if (!vertexErroredNames.current.has(item.name)) {
            errorNames.push(item.name);
            vertexErroredNames.current.add(item.name);
          }
        }
      }

      // 非批量模式下只保留一个文件（最新选择的），避免重复叠加
      if (!batch && validFiles.length > 1) {
        validFiles = [validFiles[validFiles.length - 1]];
        keys = [keys[keys.length - 1]];
      }

      setVertexKeys(keys);
      setVertexFileList(validFiles);
      if (formApiRef.current) {
        formApiRef.current.setValue('vertex_files', validFiles);
      }
      setInputs((prev) => ({ ...prev, vertex_files: validFiles }));

      if (errorNames.length > 0) {
        showError(
          t('以下文件解析失败，已忽略：{{list}}', {
            list: errorNames.join(', '),
          }),
        );
      }
    })();
  };

  const confirmMissingModelMappings = (missingModels) =>
    new Promise((resolve) => {
      const modal = Modal.confirm({
        title: t('模型未加入列表，可能无法调用'),
        content: (
          <div className='text-sm leading-6'>
            <div>
              {t(
                '模型重定向里的下列模型尚未添加到“模型”列表，调用时会因为缺少可用模型而失败：',
              )}
            </div>
            <div className='font-mono text-xs break-all text-red-600 mt-1'>
              {missingModels.join(', ')}
            </div>
            <div className='mt-2'>
              {t(
                '你可以在“自定义模型名称”处手动添加它们，然后点击填入后再提交，或者直接使用下方操作自动处理。',
              )}
            </div>
          </div>
        ),
        centered: true,
        footer: (
          <Space align='center' className='w-full justify-end'>
            <Button
              type='tertiary'
              onClick={() => {
                modal.destroy();
                resolve('cancel');
              }}
            >
              {t('返回修改')}
            </Button>
            <Button
              type='primary'
              theme='light'
              onClick={() => {
                modal.destroy();
                resolve('submit');
              }}
            >
              {t('直接提交')}
            </Button>
            <Button
              type='primary'
              theme='solid'
              onClick={() => {
                modal.destroy();
                resolve('add');
              }}
            >
              {t('添加后提交')}
            </Button>
          </Space>
        ),
      });
    });

  const resolveStatusCodeRiskConfirm = (confirmed) => {
    setStatusCodeRiskConfirmVisible(false);
    setStatusCodeRiskDetailItems([]);
    if (statusCodeRiskConfirmResolverRef.current) {
      statusCodeRiskConfirmResolverRef.current(confirmed);
      statusCodeRiskConfirmResolverRef.current = null;
    }
  };

  const confirmStatusCodeRisk = (detailItems) =>
    new Promise((resolve) => {
      statusCodeRiskConfirmResolverRef.current = resolve;
      setStatusCodeRiskDetailItems(detailItems);
      setStatusCodeRiskConfirmVisible(true);
    });

  const hasModelConfigChanged = (normalizedModels, modelMappingStr) => {
    if (!isEdit) return true;
    const initialModels = initialModelsRef.current;
    if (normalizedModels.length !== initialModels.length) {
      return true;
    }
    for (let i = 0; i < normalizedModels.length; i++) {
      if (normalizedModels[i] !== initialModels[i]) {
        return true;
      }
    }
    const normalizedMapping = (modelMappingStr || '').trim();
    const initialMapping = (initialModelMappingRef.current || '').trim();
    return normalizedMapping !== initialMapping;
  };

  const submit = async () => {
    if (loading || headerProfilesLoading) {
      showInfo(t('渠道详情仍在加载，请稍后再提交'));
      return;
    }

    const formValues = formApiRef.current ? formApiRef.current.getValues() : {};
    let localInputs = mergeChannelSubmitFormValues(formValues, inputs);

    if (localInputs.type === 57) {
      if (batch) {
        showInfo(t('Codex 渠道不支持批量创建'));
        return;
      }

      const rawKey = (localInputs.key || '').trim();
      if (!isEdit && rawKey === '') {
        showInfo(t('请输入密钥！'));
        return;
      }

      if (rawKey !== '') {
        if (!verifyJSON(rawKey)) {
          showInfo(t('密钥必须是合法的 JSON 格式！'));
          return;
        }
        try {
          const parsed = JSON.parse(rawKey);
          if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
            showInfo(t('密钥必须是 JSON 对象'));
            return;
          }
          const accessToken = String(parsed.access_token || '').trim();
          const accountId = String(parsed.account_id || '').trim();
          if (!accessToken) {
            showInfo(t('密钥 JSON 必须包含 access_token'));
            return;
          }
          if (!accountId) {
            showInfo(t('密钥 JSON 必须包含 account_id'));
            return;
          }
          localInputs.key = JSON.stringify(parsed);
        } catch (error) {
          showInfo(t('密钥必须是合法的 JSON 格式！'));
          return;
        }
      }
    }

    if (localInputs.type === 41) {
      const keyType = localInputs.vertex_key_type || 'json';
      if (keyType === 'api_key') {
        // 直接作为普通字符串密钥处理
        if (!isEdit && (!localInputs.key || localInputs.key.trim() === '')) {
          showInfo(t('请输入密钥！'));
          return;
        }
      } else {
        // JSON 服务账号密钥
        if (useManualInput) {
          if (localInputs.key && localInputs.key.trim() !== '') {
            try {
              const parsedKey = JSON.parse(localInputs.key);
              localInputs.key = JSON.stringify(parsedKey);
            } catch (err) {
              showError(t('密钥格式无效，请输入有效的 JSON 格式密钥'));
              return;
            }
          } else if (!isEdit) {
            showInfo(t('请输入密钥！'));
            return;
          }
        } else {
          // 文件上传模式
          let keys = vertexKeys;
          if (keys.length === 0 && vertexFileList.length > 0) {
            try {
              const parsed = await Promise.all(
                vertexFileList.map(async (item) => {
                  const fileObj = item.fileInstance;
                  if (!fileObj) return null;
                  const txt = await fileObj.text();
                  return JSON.parse(txt);
                }),
              );
              keys = parsed.filter(Boolean);
            } catch (err) {
              showError(t('解析密钥文件失败: {{msg}}', { msg: err.message }));
              return;
            }
          }
          if (keys.length === 0) {
            if (!isEdit) {
              showInfo(t('请上传密钥文件！'));
              return;
            } else {
              delete localInputs.key;
            }
          } else {
            localInputs.key = batch
              ? JSON.stringify(keys)
              : JSON.stringify(keys[0]);
          }
        }
      }
    }

    // 如果是编辑模式且 key 为空字符串，避免提交空值覆盖旧密钥
    if (isEdit && (!localInputs.key || localInputs.key.trim() === '')) {
      delete localInputs.key;
    }
    delete localInputs.vertex_files;

    if (!isEdit && (!localInputs.name || !localInputs.key)) {
      showInfo(t('请填写渠道名称和渠道密钥！'));
      return;
    }
    if (!Array.isArray(localInputs.models) || localInputs.models.length === 0) {
      showInfo(t('请至少选择一个模型！'));
      return;
    }
    if (
      localInputs.type === 45 &&
      (!localInputs.base_url || localInputs.base_url.trim() === '')
    ) {
      showInfo(t('请输入API地址！'));
      return;
    }
    const hasModelMapping =
      typeof localInputs.model_mapping === 'string' &&
      localInputs.model_mapping.trim() !== '';
    let parsedModelMapping = null;
    if (hasModelMapping) {
      if (!verifyJSON(localInputs.model_mapping)) {
        showInfo(t('模型映射必须是合法的 JSON 格式！'));
        return;
      }
      try {
        parsedModelMapping = JSON.parse(localInputs.model_mapping);
      } catch (error) {
        showInfo(t('模型映射必须是合法的 JSON 格式！'));
        return;
      }
    }

    const normalizedModels = (localInputs.models || [])
      .map((model) => (model || '').trim())
      .filter(Boolean);
    localInputs.models = normalizedModels;

    if (
      parsedModelMapping &&
      typeof parsedModelMapping === 'object' &&
      !Array.isArray(parsedModelMapping)
    ) {
      const modelSet = new Set(normalizedModels);
      const missingModels = Object.keys(parsedModelMapping)
        .map((key) => (key || '').trim())
        .filter((key) => key && !modelSet.has(key));
      const shouldPromptMissing =
        missingModels.length > 0 &&
        hasModelConfigChanged(normalizedModels, localInputs.model_mapping);
      if (shouldPromptMissing) {
        const confirmAction = await confirmMissingModelMappings(missingModels);
        if (confirmAction === 'cancel') {
          return;
        }
        if (confirmAction === 'add') {
          const updatedModels = Array.from(
            new Set([...normalizedModels, ...missingModels]),
          );
          localInputs.models = updatedModels;
          handleInputChange('models', updatedModels);
        }
      }
    }

    const invalidStatusCodeEntries = collectInvalidStatusCodeEntries(
      localInputs.status_code_mapping,
    );
    if (invalidStatusCodeEntries.length > 0) {
      showError(
        `${t('状态码复写包含无效的状态码')}: ${invalidStatusCodeEntries.join(', ')}`,
      );
      return;
    }

    const riskyStatusCodeRedirects = collectNewDisallowedStatusCodeRedirects(
      initialStatusCodeMappingRef.current,
      localInputs.status_code_mapping,
    );
    if (riskyStatusCodeRedirects.length > 0) {
      const confirmed = await confirmStatusCodeRisk(riskyStatusCodeRedirects);
      if (!confirmed) {
        return;
      }
    }

    const currentHeaderProfileStrategy = disableEmptyHeaderProfileStrategy(
      getHeaderProfileStrategyFromSettings(localInputs.settings),
    );
    if (currentHeaderProfileStrategy) {
      localInputs = {
        ...localInputs,
        ...applyHeaderProfileStrategyToChannelInputs({
          inputs: localInputs,
          strategy: currentHeaderProfileStrategy,
          headerProfiles,
          snapshotProfiles: currentHeaderProfileStrategy.profiles,
        }),
      };
    }
    if (currentHeaderProfileStrategy?.enabled) {
      if (
        currentHeaderProfileStrategy.mode === 'fixed' &&
        currentHeaderProfileStrategy.selectedProfileIds.length !== 1
      ) {
        showError(t('固定模式必须且只能选择 1 个客户端模板'));
        return;
      }
      if (
        (currentHeaderProfileStrategy.mode === 'round_robin' ||
          currentHeaderProfileStrategy.mode === 'random') &&
        currentHeaderProfileStrategy.selectedProfileIds.length < 1
      ) {
        showError(t('已启用客户端模板，但还没有选择模板'));
        return;
      }
    }

    if (localInputs.base_url && localInputs.base_url.endsWith('/')) {
      localInputs.base_url = localInputs.base_url.slice(
        0,
        localInputs.base_url.length - 1,
      );
    }
    const normalizedHeaderOverride = normalizeHeaderTemplateContent(
      localInputs.header_override,
      {
        allowEmpty: true,
      },
    );
    if (!normalizedHeaderOverride.ok) {
      showInfo(
        t(normalizedHeaderOverride.message, normalizedHeaderOverride.params),
      );
      return;
    }
    localInputs.header_override = normalizedHeaderOverride.value;

    if (localInputs.type === 18 && localInputs.other === '') {
      localInputs.other = 'v2.1';
    }

    // 生成渠道额外设置JSON
    const channelExtraSettings = {
      force_format: localInputs.force_format || false,
      thinking_to_content: localInputs.thinking_to_content || false,
      proxy: localInputs.proxy || '',
      pass_through_body_enabled: localInputs.pass_through_body_enabled || false,
      repair_tool_history: localInputs.repair_tool_history || false,
      system_prompt: localInputs.system_prompt || '',
      system_prompt_override: localInputs.system_prompt_override || false,
    };
    localInputs.setting = JSON.stringify(channelExtraSettings);

    // 处理 settings 字段（包括企业账户设置和字段透传控制）
    let settings = {};
    if (localInputs.settings) {
      try {
        settings = JSON.parse(localInputs.settings);
      } catch (error) {
        console.error('解析settings失败:', error);
      }
    }

    // type === 20: 设置企业账户标识，无论是true还是false都要传到后端
    if (localInputs.type === 20) {
      settings.openrouter_enterprise =
        localInputs.is_enterprise_account === true;
    }

    // type === 33 (AWS): 保存 aws_key_type 到 settings
    if (localInputs.type === 33) {
      settings.aws_key_type = localInputs.aws_key_type || 'ak_sk';
    }

    // type === 41 (Vertex): 始终保存 vertex_key_type 到 settings，避免编辑时被重置
    if (localInputs.type === 41) {
      settings.vertex_key_type = localInputs.vertex_key_type || 'json';
    } else if ('vertex_key_type' in settings) {
      delete settings.vertex_key_type;
    }

    // type === 1 (OpenAI) 或 type === 14 (Claude): 设置字段透传控制（显式保存布尔值）
    if (localInputs.type === 1 || localInputs.type === 14) {
      settings.allow_service_tier = localInputs.allow_service_tier === true;
      // 仅 OpenAI 渠道需要 store / safety_identifier / include_obfuscation
      if (localInputs.type === 1) {
        resetResponsesCompactAutoFallbackOnModeChange(
          settings,
          localInputs.responses_compact_mode,
          initialResponsesCompactModeRef.current,
        );
        Object.assign(
          settings,
          buildResponsesCompactSettings(
            localInputs.type,
            localInputs.responses_compact_mode,
            localInputs.responses_compact_context_fallback,
            localInputs.responses_compact_summary_model_fallback,
            localInputs.responses_compact_summary_fallback_models,
            localInputs.responses_compact_auto_fallback_retry_interval_hours,
            localInputs.responses_upstream_profile,
            localInputs.responses_remote_compaction_first_data_timeout_seconds,
            localInputs.prefer_for_responses_compaction_when_namespace_unsupported,
          ),
        );
        settings.disable_store = localInputs.disable_store === true;
        settings.allow_safety_identifier =
          localInputs.allow_safety_identifier === true;
        settings.allow_include_obfuscation =
          localInputs.allow_include_obfuscation === true;
      }
      if (localInputs.type === 14) {
        settings.allow_inference_geo = localInputs.allow_inference_geo === true;
        settings.allow_speed = localInputs.allow_speed === true;
        settings.claude_beta_query = localInputs.claude_beta_query === true;
      }
    }
    if (
      localInputs.type === 1 ||
      localInputs.type === 3 ||
      localInputs.type === 57
    ) {
      settings.strip_codex_encrypted_context =
        localInputs.strip_codex_encrypted_context === true;
    } else if ('strip_codex_encrypted_context' in settings) {
      delete settings.strip_codex_encrypted_context;
    }
    if (localInputs.type === 57) {
      settings.codex_folded_sse_enabled =
        localInputs.codex_folded_sse_enabled === true;
    } else {
      delete settings.codex_folded_sse_enabled;
    }
    if (localInputs.type !== 1) {
      clearResponsesCompactSettings(settings);
    }
    if (supportsResponsesBootstrapRecovery(localInputs.type)) {
      settings.responses_stream_bootstrap_recovery_enabled =
        localInputs.responses_stream_bootstrap_recovery_enabled === true;
    } else {
      settings.responses_stream_bootstrap_recovery_enabled = false;
    }

    settings.upstream_model_update_check_enabled =
      localInputs.upstream_model_update_check_enabled === true;
    settings.upstream_model_update_auto_sync_enabled =
      settings.upstream_model_update_check_enabled &&
      localInputs.upstream_model_update_auto_sync_enabled === true;
    settings.upstream_model_update_ignored_models = Array.from(
      new Set(
        String(localInputs.upstream_model_update_ignored_models || '')
          .split(',')
          .map((model) => model.trim())
          .filter(Boolean),
      ),
    );
    if (
      !Array.isArray(settings.upstream_model_update_last_detected_models) ||
      !settings.upstream_model_update_check_enabled
    ) {
      settings.upstream_model_update_last_detected_models = [];
    }
    if (typeof settings.upstream_model_update_last_check_time !== 'number') {
      settings.upstream_model_update_last_check_time = 0;
    }
    settings.auxiliary_request_header_policy_enabled =
      localInputs.auxiliary_request_header_policy_enabled !== false;

    const maxPromptTokens = Math.trunc(
      Number(localInputs.max_prompt_tokens || 0),
    );
    if (Number.isFinite(maxPromptTokens) && maxPromptTokens > 0) {
      settings.max_prompt_tokens = maxPromptTokens;
    } else if ('max_prompt_tokens' in settings) {
      delete settings.max_prompt_tokens;
    }

    const claudeUsageCacheScope = normalizeClaudeUsageCacheScope(
      localInputs.claude_usage_cache_scope,
    );
    if (claudeUsageCacheScope) {
      settings.claude_usage_cache_scope = claudeUsageCacheScope;
    } else if ('claude_usage_cache_scope' in settings) {
      // 选回「不判重」时删键而不是存空串，保持后端默认口径的存储形状。
      delete settings.claude_usage_cache_scope;
    }

    const requestBodyLimitMaxBytes = Math.trunc(
      Number(localInputs.request_body_limit_max_bytes || 0),
    );
    if (
      Number.isFinite(requestBodyLimitMaxBytes) &&
      requestBodyLimitMaxBytes > 0
    ) {
      const currentLimit =
        settings.request_body_limit &&
        typeof settings.request_body_limit === 'object' &&
        !Array.isArray(settings.request_body_limit)
          ? settings.request_body_limit
          : {};
      const valueChanged =
        Number(currentLimit.max_bytes) !== requestBodyLimitMaxBytes;
      settings.request_body_limit = {
        ...currentLimit,
        max_bytes: requestBodyLimitMaxBytes,
        observed_at:
          !valueChanged && typeof currentLimit.observed_at === 'number'
            ? currentLimit.observed_at
            : Math.floor(Date.now() / 1000),
        source:
          !valueChanged &&
          typeof currentLimit.source === 'string' &&
          currentLimit.source.trim()
            ? currentLimit.source
            : 'manual',
        reason:
          !valueChanged &&
          typeof currentLimit.reason === 'string' &&
          currentLimit.reason.trim()
            ? currentLimit.reason
            : 'manual override',
      };
    } else if ('request_body_limit' in settings) {
      delete settings.request_body_limit;
    }
    localInputs.settings = JSON.stringify(settings);

    // 清理不需要发送到后端的字段
    delete localInputs.force_format;
    delete localInputs.thinking_to_content;
    delete localInputs.proxy;
    delete localInputs.pass_through_body_enabled;
    delete localInputs.repair_tool_history;
    delete localInputs.system_prompt;
    delete localInputs.system_prompt_override;
    delete localInputs.is_enterprise_account;
    // 顶层的 vertex_key_type 不应发送给后端
    delete localInputs.vertex_key_type;
    // 顶层的 aws_key_type 不应发送给后端
    delete localInputs.aws_key_type;
    // 清理字段透传控制的临时字段
    delete localInputs.allow_service_tier;
    delete localInputs.disable_store;
    delete localInputs.allow_safety_identifier;
    delete localInputs.allow_include_obfuscation;
    delete localInputs.strip_codex_encrypted_context;
    delete localInputs.codex_folded_sse_enabled;
    delete localInputs.allow_inference_geo;
    delete localInputs.allow_speed;
    delete localInputs.claude_beta_query;
    delete localInputs.responses_upstream_profile;
    delete localInputs.responses_compact_mode;
    delete localInputs.responses_compact_auto_fallback_retry_interval_hours;
    delete localInputs.responses_remote_compaction_first_data_timeout_seconds;
    delete localInputs.responses_compact_context_fallback;
    delete localInputs.responses_compact_summary_model_fallback;
    delete localInputs.responses_compact_summary_fallback_models;
    delete localInputs.prefer_for_responses_compaction_when_namespace_unsupported;
    delete localInputs.responses_stream_bootstrap_recovery_enabled;
    delete localInputs.upstream_model_update_check_enabled;
    delete localInputs.upstream_model_update_auto_sync_enabled;
    delete localInputs.upstream_model_update_last_check_time;
    delete localInputs.upstream_model_update_last_detected_models;
    delete localInputs.upstream_model_update_ignored_models;
    delete localInputs.request_body_limit_max_bytes;
    delete localInputs.max_prompt_tokens;
    delete localInputs.claude_usage_cache_scope;
    delete localInputs.auxiliary_request_header_policy_enabled;
    delete localInputs.require_codex_dynamic_header_identity;
    if (legacyRouteFieldsReadOnly) {
      delete localInputs.priority;
      delete localInputs.weight;
    }

    let res;
    localInputs.auto_ban = localInputs.auto_ban ? 1 : 0;
    localInputs.models = localInputs.models.join(',');
    localInputs.group = (localInputs.groups || []).join(',');

    let mode = 'single';
    if (batch) {
      mode = multiToSingle ? 'multi_to_single' : 'batch';
    }

    if (isEdit) {
      res = await API.put(`/api/channel/`, {
        ...localInputs,
        id: parseInt(channelId),
        key_mode: isMultiKeyChannel ? keyMode : undefined, // 只在多key模式下传递
      });
    } else {
      res = await API.post(`/api/channel/`, {
        mode: mode,
        multi_key_mode: mode === 'multi_to_single' ? multiKeyMode : undefined,
        channel: localInputs,
      });
    }
    const { success, message } = res.data;
    if (success) {
      if (isEdit) {
        showSuccess(t('渠道更新成功！'));
      } else {
        showSuccess(t('渠道创建成功！'));
        setInputs(originInputs);
      }
      props.refresh();
      props.handleClose();
    } else {
      showError(message);
    }
  };

  const hasHeaderOverrideDraft =
    typeof inputs.header_override === 'string' &&
    inputs.header_override.trim().length > 0;
  const hasAdvancedRequestPolicy =
    !paramOverrideMeta.isEmpty ||
    !statusCodeMappingMeta.isEmpty ||
    hasHeaderOverrideDraft;
  const openRequestPolicyModal = (
    focusAdvanced = false,
    openLibrary = false,
  ) => {
    const activeKeys = [];
    // Advanced entry opens panels with existing content; invalid JSON is always expanded.
    if (focusAdvanced && !paramOverrideMeta.isEmpty) {
      activeKeys.push('param-override-panel');
    } else if (!paramOverrideMeta.isValid) {
      activeKeys.push('param-override-panel');
    }
    if (focusAdvanced && !statusCodeMappingMeta.isEmpty) {
      activeKeys.push('status-code-panel');
    } else if (!statusCodeMappingMeta.isValid) {
      activeKeys.push('status-code-panel');
    }
    if (focusAdvanced && hasHeaderOverrideDraft) {
      activeKeys.push('legacy-header-panel');
    }
    // If users explicitly ask for advanced settings but nothing exists yet, open the first editable panel.
    if (focusAdvanced && activeKeys.length === 0) {
      activeKeys.push('param-override-panel');
    }
    setRequestPolicyAdvancedKeys(activeKeys);
    setRequestPolicyModalVisible(true);
    if (openLibrary) {
      setRequestPolicyLibraryOpenSignal((value) => value + 1);
    }
  };
  const openRequestPolicyAdvancedFromCard = () => {
    requestPolicyPendingFocusRef.current = {
      targetName: CHANNEL_EDIT_FOCUS_TARGETS.PARAM_OVERRIDE,
      text: t('高级请求规则'),
      hint: t('参数覆盖在这里'),
    };
    openRequestPolicyModal(true);
  };
  const openRequestHeaderAdvancedModal = () => {
    const activeKeys = [];
    if (hasHeaderOverrideDraft) {
      activeKeys.push('header-override-panel');
    }
    setRequestHeaderAdvancedPanelKeys(activeKeys);
    setRequestHeaderAdvancedVisible(true);
  };
  const toggleAdvancedSettings = (open) => {
    setAdvancedSettingsOpen(open);
    localStorage.setItem(ADVANCED_SETTINGS_EXPANDED_KEY, String(open));
  };
  const requestPolicyOverviewText = headerProfileStrategy.enabled
    ? headerProfilePolicyMeta.summary
    : hasAdvancedRequestPolicy
      ? t('未选择客户端模板，但已启用高级规则')
      : t('默认不修改请求；需要伪装浏览器或 AI 客户端时再选择模板');
  const requestHeaderAdvancedCount = hasHeaderOverrideDraft ? 1 : 0;
  const requestHeaderAdvancedSummary =
    requestHeaderAdvancedCount === 0 ? t('未配置') : t('旧版覆盖待处理');
  const requestHeaderAdvancedTags = [
    hasHeaderOverrideDraft ? t('请求头覆盖') : null,
  ].filter(Boolean);

  // 密钥去重函数
  const deduplicateKeys = () => {
    const currentKey = formApiRef.current?.getValue('key') || inputs.key || '';

    if (!currentKey.trim()) {
      showInfo(t('请先输入密钥'));
      return;
    }

    // 按行分割密钥
    const keyLines = currentKey.split('\n');
    const beforeCount = keyLines.length;

    // 使用哈希表去重，保持原有顺序
    const keySet = new Set();
    const deduplicatedKeys = [];

    keyLines.forEach((line) => {
      const trimmedLine = line.trim();
      if (trimmedLine && !keySet.has(trimmedLine)) {
        keySet.add(trimmedLine);
        deduplicatedKeys.push(trimmedLine);
      }
    });

    const afterCount = deduplicatedKeys.length;
    const deduplicatedKeyText = deduplicatedKeys.join('\n');

    // 更新表单和状态
    if (formApiRef.current) {
      formApiRef.current.setValue('key', deduplicatedKeyText);
    }
    handleInputChange('key', deduplicatedKeyText);

    // 显示去重结果
    const message = t(
      '去重完成：去重前 {{before}} 个密钥，去重后 {{after}} 个密钥',
      {
        before: beforeCount,
        after: afterCount,
      },
    );

    if (beforeCount === afterCount) {
      showInfo(t('未发现重复密钥'));
    } else {
      showSuccess(message);
    }
  };

  const addCustomModels = () => {
    if (customModel.trim() === '') return;
    const modelArray = customModel.split(',').map((model) => model.trim());

    let localModels = [...inputs.models];
    let localModelOptions = [...modelOptions];
    const addedModels = [];

    modelArray.forEach((model) => {
      if (model && !localModels.includes(model)) {
        localModels.push(model);
        localModelOptions.push({
          key: model,
          label: model,
          value: model,
        });
        addedModels.push(model);
      }
    });

    setModelOptions(localModelOptions);
    setCustomModel('');
    handleInputChange('models', localModels);

    if (addedModels.length > 0) {
      showSuccess(
        t('已新增 {{count}} 个模型：{{list}}', {
          count: addedModels.length,
          list: addedModels.join(', '),
        }),
      );
    } else {
      showInfo(t('未发现新增模型'));
    }
  };

  const batchAllowed = (!isEdit || isMultiKeyChannel) && inputs.type !== 57;
  const batchExtra = batchAllowed ? (
    <Space>
      {!isEdit && (
        <Checkbox
          disabled={isEdit}
          checked={batch}
          onChange={(e) => {
            const checked = e.target.checked;

            if (!checked && vertexFileList.length > 1) {
              Modal.confirm({
                title: t('切换为单密钥模式'),
                content: t(
                  '将仅保留第一个密钥文件，其余文件将被移除，是否继续？',
                ),
                onOk: () => {
                  const firstFile = vertexFileList[0];
                  const firstKey = vertexKeys[0] ? [vertexKeys[0]] : [];

                  setVertexFileList([firstFile]);
                  setVertexKeys(firstKey);

                  formApiRef.current?.setValue('vertex_files', [firstFile]);
                  setInputs((prev) => ({ ...prev, vertex_files: [firstFile] }));

                  setBatch(false);
                  setMultiToSingle(false);
                  setMultiKeyMode('random');
                },
                onCancel: () => {
                  setBatch(true);
                },
                centered: true,
              });
              return;
            }

            setBatch(checked);
            if (!checked) {
              setMultiToSingle(false);
              setMultiKeyMode('random');
            } else {
              // 批量模式下禁用手动输入，并清空手动输入的内容
              setUseManualInput(false);
              if (inputs.type === 41) {
                // 清空手动输入的密钥内容
                if (formApiRef.current) {
                  formApiRef.current.setValue('key', '');
                }
                handleInputChange('key', '');
              }
            }
          }}
          name='components-table-channels-modals-editchannelmodal-checkbox-1'
        >
          {t('批量创建')}
        </Checkbox>
      )}
      {batch && (
        <>
          <Checkbox
            disabled={isEdit}
            checked={multiToSingle}
            onChange={() => {
              setMultiToSingle((prev) => {
                const nextValue = !prev;
                setInputs((prevInputs) => {
                  const newInputs = { ...prevInputs };
                  if (nextValue) {
                    newInputs.multi_key_mode = multiKeyMode;
                  } else {
                    delete newInputs.multi_key_mode;
                  }
                  return newInputs;
                });
                return nextValue;
              });
            }}
            name='components-table-channels-modals-editchannelmodal-checkbox-2'
          >
            {t('密钥聚合模式')}
          </Checkbox>

          {inputs.type !== 41 && (
            <Button
              size='small'
              type='tertiary'
              theme='outline'
              onClick={deduplicateKeys}
              style={{ textDecoration: 'underline' }}
            >
              {t('密钥去重')}
            </Button>
          )}
        </>
      )}
    </Space>
  ) : null;

  const channelOptionList = useMemo(
    () =>
      CHANNEL_OPTIONS.map((opt) => ({
        ...opt,
        label: t(opt.label),
      })),
    [t],
  );

  const renderChannelOption = (renderProps) => {
    const {
      disabled,
      selected,
      label,
      value,
      focused,
      className,
      style,
      onMouseEnter,
      onClick,
      ...rest
    } = renderProps;

    const searchWords = channelSearchValue ? [channelSearchValue] : [];

    // 构建样式类名
    const optionClassName = [
      'flex items-center gap-3 px-3 py-2 transition-all duration-200 rounded-lg mx-2 my-1',
      focused && 'bg-blue-50 shadow-sm',
      selected &&
        'bg-blue-100 text-blue-700 shadow-lg ring-2 ring-blue-200 ring-opacity-50',
      disabled && 'opacity-50 cursor-not-allowed',
      !disabled && 'hover:bg-gray-50 hover:shadow-md cursor-pointer',
      className,
    ]
      .filter(Boolean)
      .join(' ');

    return (
      <div
        style={style}
        className={optionClassName}
        onClick={() => !disabled && onClick()}
        onMouseEnter={(e) => onMouseEnter()}
      >
        <div className='flex items-center gap-3 w-full'>
          <div className='flex-shrink-0 w-5 h-5 flex items-center justify-center'>
            {getChannelIcon(value)}
          </div>
          <div className='flex-1 min-w-0'>
            <Highlight
              sourceString={label}
              searchWords={searchWords}
              className='text-sm font-medium truncate'
            />
          </div>
          {selected && (
            <div className='flex-shrink-0 text-blue-600'>
              <svg
                width='16'
                height='16'
                viewBox='0 0 16 16'
                fill='currentColor'
              >
                <path d='M13.78 4.22a.75.75 0 010 1.06l-7.25 7.25a.75.75 0 01-1.06 0L2.22 9.28a.75.75 0 011.06-1.06L6 10.94l6.72-6.72a.75.75 0 011.06 0z' />
              </svg>
            </div>
          )}
        </div>
      </div>
    );
  };

  return (
    <>
      <SideSheet
        placement={isEdit ? 'right' : 'left'}
        title={
          <div className='flex items-center justify-between w-full'>
            <Space>
              <Tag color='blue' shape='circle'>
                {isEdit ? t('编辑') : t('新建')}
              </Tag>
              <Title heading={4} className='m-0'>
                {isEdit ? t('更新渠道信息') : t('创建新的渠道')}
              </Title>
            </Space>
            {!isEdit && (
              <Button
                size='small'
                type='tertiary'
                className='ec-dbcd0a3c01b55203 shrink-0'
                icon={<IconBolt />}
                onClick={pasteFromClipboard}
              >
                {t('从剪贴板粘贴配置')}
              </Button>
            )}
          </div>
        }
        bodyStyle={{ padding: isMobile ? '12px 12px 16px' : '16px 20px 20px' }}
        visible={props.visible}
        width={isMobile ? '100%' : DESKTOP_CHANNEL_SHEET_WIDTH}
        footer={
          <div className='flex justify-end items-center gap-2'>
            <Button
              theme='solid'
              onClick={() => formApiRef.current?.submitForm()}
              icon={<IconSave />}
              loading={loading || headerProfilesLoading}
              disabled={loading || headerProfilesLoading}
            >
              {t('提交')}
            </Button>
            <Button
              theme='light'
              type='primary'
              onClick={handleCancel}
              icon={<IconClose />}
            >
              {t('取消')}
            </Button>
          </div>
        }
        closeIcon={null}
        onCancel={() => handleCancel()}
      >
        <Form
          key={isEdit ? 'edit' : 'new'}
          initValues={originInputs}
          getFormApi={(api) => (formApiRef.current = api)}
          onSubmit={submit}
        >
          {() => {
            const useInlineAdvancedSettings =
              isMobile ||
              viewportWidth < MIN_VIEWPORT_FOR_DETACHED_ADVANCED_PANEL;
            const advancedSettingsToggleLabel = advancedSettingsOpen
              ? t('收起')
              : useInlineAdvancedSettings
                ? t('展开')
                : isEdit
                  ? t('向左展开')
                  : t('向右展开');
            const advancedSettingsIconTransform = advancedSettingsOpen
              ? 'rotate(180deg)'
              : useInlineAdvancedSettings
                ? 'rotate(0deg)'
                : isEdit
                  ? 'rotate(90deg)'
                  : 'rotate(-90deg)';
            const advancedSettingsContent = (
              <div className='space-y-4'>
                <div className='pb-3 border-b border-gray-100'>
                  <Text className='text-sm font-medium text-gray-500 mb-3 block'>
                    {t('渠道请求体大小限制')}
                  </Text>
                  <Form.InputNumber
                    field='request_body_limit_max_bytes'
                    label={t('请求体大小限制（字节）')}
                    min={0}
                    precision={0}
                    value={Math.max(
                      0,
                      Math.trunc(
                        Number(inputs.request_body_limit_max_bytes || 0),
                      ),
                    )}
                    onChange={(value) =>
                      handleChannelOtherSettingsChange(
                        'request_body_limit_max_bytes',
                        Number.isFinite(Number(value))
                          ? Math.max(0, Math.trunc(Number(value)))
                          : 0,
                      )
                    }
                    extraText={t(
                      '设为 0 删除渠道限制；启用全局防护后，上游 413 响应可以自动更新该值。',
                    )}
                  />
                </div>
                <div className='pb-3 border-b border-gray-100'>
                  <Form.InputNumber
                    field='max_prompt_tokens'
                    label={t('单次请求最大提示词令牌数')}
                    min={0}
                    precision={0}
                    value={Math.max(
                      0,
                      Math.trunc(Number(inputs.max_prompt_tokens || 0)),
                    )}
                    onChange={(value) =>
                      handleChannelOtherSettingsChange(
                        'max_prompt_tokens',
                        Number.isFinite(Number(value))
                          ? Math.max(0, Math.trunc(Number(value)))
                          : 0,
                      )
                    }
                    extraText={t(
                      '估算提示词令牌超过该值的请求会在路由时跳过此渠道（0 表示不限制）。适用于会拒绝或错误计算长上下文的上游。',
                    )}
                  />
                </div>
                <div className='pb-3 border-b border-gray-100'>
                  <Form.Select
                    field='claude_usage_cache_scope'
                    label={t('Claude usage 缓存口径')}
                    optionList={CLAUDE_USAGE_CACHE_SCOPE_OPTIONS.map(
                      (option) => ({
                        ...option,
                        label: t(option.label),
                      }),
                    )}
                    style={{ width: '100%' }}
                    value={claudeUsageCacheScopeToUiValue(
                      inputs.claude_usage_cache_scope,
                    )}
                    onChange={(value) =>
                      handleChannelOtherSettingsChange(
                        'claude_usage_cache_scope',
                        claudeUsageCacheScopeToSettingsValue(value),
                      )
                    }
                    extraText={t(
                      'Anthropic 规范要求 input_tokens 不含缓存；部分上游把缓存折进 input_tokens 又单列 cache，会让缓存段被计两遍（上下文约 2 倍、账单同步放大）。这里声明上游已折入哪几组缓存，声明后计费、日志与客户端读到的 input_tokens 一起判重；守规范上游请保持「不判重」。',
                    )}
                  />
                </div>
                {inputs.type === 57 && (
                  <div className='pb-3 border-b border-gray-100'>
                    <Form.Switch
                      field='codex_folded_sse_enabled'
                      label={t('Codex folded SSE continuation')}
                      checkedText={t('开')}
                      uncheckedText={t('关')}
                      onChange={(value) =>
                        handleChannelOtherSettingsChange(
                          'codex_folded_sse_enabled',
                          value,
                        )
                      }
                      extraText={t(
                        '启用 Codex Responses 流式推理截断续写折叠。默认关闭，仅作用于 Codex SSE，不作用于 WebSocket 或 compact。',
                      )}
                    />
                  </div>
                )}
                {(inputs.type === 1 ||
                  inputs.type === 3 ||
                  inputs.type === 57) && (
                  <div className='pb-3 border-b border-gray-100'>
                    <Form.Switch
                      field='strip_codex_encrypted_context'
                      label={t('清理 Codex 加密上下文')}
                      checkedText={t('开')}
                      uncheckedText={t('关')}
                      checked={inputs.strip_codex_encrypted_context === true}
                      onChange={(value) =>
                        handleChannelOtherSettingsChange(
                          'strip_codex_encrypted_context',
                          value === true,
                        )
                      }
                      extraText={t('拒绝本渠道接收加密推理回放请求。')}
                    />
                  </div>
                )}
                {(inputs.type === 1 ||
                  inputs.type === 3 ||
                  inputs.type === 57) && (
                  <div className='pb-3 border-b border-gray-100'>
                    <div className='flex items-center justify-between gap-3'>
                      <Typography.Text strong>
                        {t('加密推理回放能力')}
                      </Typography.Text>
                      {capabilityLoading ? (
                        <Spin size='small' />
                      ) : (
                        <Tag color={capabilityTagColor(capabilityData)}>
                          {t(resolveCapabilityLabel(capabilityData))}
                        </Tag>
                      )}
                    </div>
                    {capabilityData && (
                      <div className='mt-2 space-y-1 text-xs text-gray-600'>
                        <div>
                          {t('来源')}:{' '}
                          {capabilityData.encrypted_reasoning_replay?.source
                            ? t(
                                resolveCapabilitySourceLabel(
                                  capabilityData.encrypted_reasoning_replay
                                    .source,
                                ),
                              )
                            : '-'}
                          {capabilityData.encrypted_reasoning_replay
                            ?.upstream_profile
                            ? ` · ${t('上游配置')}: ${capabilityData.encrypted_reasoning_replay.upstream_profile}`
                            : ''}
                        </div>
                        {capabilityData.encrypted_reasoning_replay
                          ?.observation && (
                          <div className='space-y-0.5 rounded border p-2 font-mono text-[11px]'>
                            <div>
                              {t('观测')}:{' '}
                              {capabilityData.encrypted_reasoning_replay
                                .observation.status
                                ? t(
                                    resolveObservationStatusLabel(
                                      capabilityData.encrypted_reasoning_replay
                                        .observation.status,
                                    ),
                                  )
                                : '-'}
                              {' · '}
                              {t('证据')}:{' '}
                              {capabilityData.encrypted_reasoning_replay
                                .observation.evidence_count || 0}
                              {capabilityData.encrypted_reasoning_replay
                                .observation.model
                                ? ` · ${t('模型')}: ${capabilityData.encrypted_reasoning_replay.observation.model}`
                                : ''}
                            </div>
                            {capabilityData.encrypted_reasoning_replay
                              .observation.reason && (
                              <div className='break-all text-gray-500'>
                                {
                                  capabilityData.encrypted_reasoning_replay
                                    .observation.reason
                                }
                              </div>
                            )}
                            <Button
                              size='small'
                              theme='borderless'
                              loading={capabilityClearing}
                              disabled={capabilityClearing}
                              onClick={clearCapabilityObservation}
                            >
                              {t('清除观测')}
                            </Button>
                          </div>
                        )}
                        {(capabilityData.skip_counts_24h || []).length > 0 ? (
                          <div className='space-y-0.5'>
                            <div>
                              {t('最近 24 小时路由跳过次数（本实例）')}:
                            </div>
                            {capabilityData.skip_counts_24h.map((row) => (
                              <div
                                key={row.reason}
                                className='font-mono text-[11px]'
                              >
                                {row.reason} x {row.count}
                              </div>
                            ))}
                          </div>
                        ) : (
                          <div>{t('最近 24 小时没有路由跳过记录')}</div>
                        )}
                      </div>
                    )}
                  </div>
                )}
                {inputs.type === 1 && (
                  <div className='pb-3 border-b border-gray-100'>
                    <Form.Select
                      field='responses_upstream_profile'
                      label={t('Responses 上游兼容档案')}
                      placeholder={t('请选择上游兼容档案')}
                      optionList={RESPONSES_UPSTREAM_PROFILE_OPTIONS.map(
                        (option) => ({
                          ...option,
                          label: t(option.label),
                        }),
                      )}
                      style={{ width: '100%' }}
                      value={
                        inputs.responses_upstream_profile ||
                        RESPONSES_UPSTREAM_PROFILE_SELECT_DEFAULT
                      }
                      onChange={handleResponsesUpstreamProfileChange}
                      extraText={
                        hasResponsesProxyCompatibilityProfile(
                          inputs.responses_upstream_profile,
                        )
                          ? t(
                              '代理兼容档案会移除加密推理并将 Responses Compact 走模拟摘要。',
                            )
                          : t(
                              '选择原版 OpenAI、new-api、sub2api 或代理中转站的兼容处理方式。',
                            )
                      }
                    />
                    <Form.Select
                      field='responses_compact_mode'
                      label={t('Responses Compact 能力')}
                      placeholder={t('请选择 Responses Compact 处理方式')}
                      optionList={RESPONSES_COMPACT_MODE_OPTIONS.map(
                        (option) => ({
                          ...option,
                          label: t(option.label),
                        }),
                      )}
                      style={{ width: '100%' }}
                      value={
                        inputs.responses_compact_mode ||
                        RESPONSES_COMPACT_MODE_DEFAULT
                      }
                      onChange={(value) =>
                        handleChannelOtherSettingsChange(
                          'responses_compact_mode',
                          normalizeResponsesCompactMode(value),
                        )
                      }
                      extraText={t(
                        '控制该 OpenAI 渠道是否接收 /v1/responses/compact 请求。原生模式会保留 compact 路径并映射内部 compact 模型名。',
                      )}
                    />
                    <Form.Switch
                      field='responses_compact_context_fallback'
                      label={t('原生 compact 上下文超限时回退')}
                      checkedText={t('开')}
                      uncheckedText={t('关')}
                      checked={
                        inputs.responses_compact_context_fallback !== false
                      }
                      onChange={(value) =>
                        handleChannelOtherSettingsChange(
                          'responses_compact_context_fallback',
                          value,
                        )
                      }
                      extraText={t(
                        '原生 compact 因上下文过大失败时，改用模拟摘要重试。',
                      )}
                    />
                    <Form.Switch
                      field='prefer_for_responses_compaction_when_namespace_unsupported'
                      label={t('Namespace 不支持时优先用于压缩请求')}
                      checkedText={t('开')}
                      uncheckedText={t('关')}
                      checked={
                        inputs.prefer_for_responses_compaction_when_namespace_unsupported !==
                        false
                      }
                      onChange={(value) =>
                        handleChannelOtherSettingsChange(
                          'prefer_for_responses_compaction_when_namespace_unsupported',
                          value,
                        )
                      }
                      extraText={t(
                        '当 namespace 工具明确不支持时，优先将压缩请求路由到此渠道；缺少该设置时默认开启。',
                      )}
                    />
                    <Form.InputNumber
                      field='responses_compact_auto_fallback_retry_interval_hours'
                      label={t('自动回退重试间隔（小时）')}
                      min={
                        RESPONSES_COMPACT_AUTO_FALLBACK_RETRY_INTERVAL_HOURS_MIN
                      }
                      max={
                        RESPONSES_COMPACT_AUTO_FALLBACK_RETRY_INTERVAL_HOURS_MAX
                      }
                      precision={0}
                      value={normalizeResponsesCompactAutoFallbackRetryIntervalHours(
                        inputs.responses_compact_auto_fallback_retry_interval_hours,
                      )}
                      onChange={(value) =>
                        handleChannelOtherSettingsChange(
                          'responses_compact_auto_fallback_retry_interval_hours',
                          normalizeResponsesCompactAutoFallbackRetryIntervalHours(
                            value,
                          ),
                        )
                      }
                      extraText={t(
                        '原生 compact 失败后，在该间隔内使用模拟摘要；默认 3 小时。',
                      )}
                    />
                    <Form.InputNumber
                      field='responses_remote_compaction_first_data_timeout_seconds'
                      label={t('远程压缩首个 data 事件超时（秒）')}
                      min={
                        RESPONSES_REMOTE_COMPACTION_FIRST_DATA_TIMEOUT_SECONDS_DEFAULT
                      }
                      max={
                        RESPONSES_REMOTE_COMPACTION_FIRST_DATA_TIMEOUT_SECONDS_MAX
                      }
                      precision={0}
                      value={normalizeResponsesRemoteCompactionFirstDataTimeoutSeconds(
                        inputs.responses_remote_compaction_first_data_timeout_seconds,
                      )}
                      onChange={(value) =>
                        handleChannelOtherSettingsChange(
                          'responses_remote_compaction_first_data_timeout_seconds',
                          normalizeResponsesRemoteCompactionFirstDataTimeoutSeconds(
                            value,
                          ),
                        )
                      }
                      extraText={t(
                        'remote_compaction_v2 上游在此时间内未发送 SSE data 时，自动改用模拟摘要重试；设为 0 关闭。',
                      )}
                    />
                    <Form.Switch
                      field='responses_compact_summary_model_fallback'
                      label={t('模拟摘要模型超限时回退')}
                      checkedText={t('开')}
                      uncheckedText={t('关')}
                      checked={
                        inputs.responses_compact_summary_model_fallback !==
                        false
                      }
                      onChange={(value) =>
                        handleChannelOtherSettingsChange(
                          'responses_compact_summary_model_fallback',
                          value,
                        )
                      }
                      extraText={t(
                        '模拟摘要超过当前模型上下文时，使用配置的回退模型重试。',
                      )}
                    />
                    <Form.Input
                      field='responses_compact_summary_fallback_models'
                      label={t('模拟摘要回退模型')}
                      placeholder={RESPONSES_COMPACT_SUMMARY_FALLBACK_MODELS_DEFAULT.join(
                        ',',
                      )}
                      disabled={
                        inputs.responses_compact_summary_model_fallback ===
                        false
                      }
                      value={
                        inputs.responses_compact_summary_fallback_models ?? ''
                      }
                      onChange={(value) =>
                        handleChannelOtherSettingsChange(
                          'responses_compact_summary_fallback_models',
                          value,
                        )
                      }
                      extraText={t(
                        '按顺序使用的模型名称，多个模型用英文逗号分隔，例如 gpt-5.4。',
                      )}
                    />
                  </div>
                )}

                {/* Upstream Model Management Section */}
                {MODEL_FETCHABLE_CHANNEL_TYPES.has(inputs.type) && (
                  <div className='pb-3 border-b border-gray-100'>
                    <Text className='text-sm font-medium text-gray-500 mb-3 block'>
                      {t('上游模型管理')}
                    </Text>

                    <Form.Switch
                      field='upstream_model_update_check_enabled'
                      label={t('是否检测上游模型更新')}
                      checkedText={t('开')}
                      uncheckedText={t('关')}
                      onChange={(value) =>
                        handleChannelOtherSettingsChange(
                          'upstream_model_update_check_enabled',
                          value,
                        )
                      }
                      extraText={t(
                        '开启后由后端定时任务检测该渠道上游模型变化',
                      )}
                    />
                    <Form.Switch
                      field='upstream_model_update_auto_sync_enabled'
                      label={t('是否自动同步上游模型更新')}
                      checkedText={t('开')}
                      uncheckedText={t('关')}
                      disabled={!inputs.upstream_model_update_check_enabled}
                      onChange={(value) =>
                        handleChannelOtherSettingsChange(
                          'upstream_model_update_auto_sync_enabled',
                          value,
                        )
                      }
                      extraText={t(
                        '开启后检测到新增模型会自动加入当前渠道模型列表',
                      )}
                    />
                    <Form.Input
                      field='upstream_model_update_ignored_models'
                      label={t('已忽略模型')}
                      placeholder={t(
                        '例如：gpt-4.1-nano,regex:^claude-.*$,regex:^sora-.*$',
                      )}
                      extraText={t(
                        '支持精确匹配；使用 regex: 开头可按正则匹配。',
                      )}
                      onChange={(value) =>
                        handleInputChange(
                          'upstream_model_update_ignored_models',
                          value,
                        )
                      }
                      showClear
                    />
                    <div className='text-xs text-gray-500 mb-2'>
                      {t('上次检测时间')}:&nbsp;
                      {formatUnixTime(
                        inputs.upstream_model_update_last_check_time,
                      )}
                    </div>
                    <div className='text-xs text-gray-500 mb-3'>
                      {t('上次检测到可加入模型')}:&nbsp;
                      {upstreamDetectedModels.length === 0 ? (
                        t('暂无')
                      ) : (
                        <>
                          <Tooltip
                            position='topLeft'
                            content={
                              <div className='max-w-[640px] break-all text-xs leading-5'>
                                {upstreamDetectedModels.join(', ')}
                              </div>
                            }
                          >
                            <span className='cursor-help break-all'>
                              {upstreamDetectedModelsPreview.join(', ')}
                            </span>
                          </Tooltip>
                          <span className='ml-1 text-gray-400'>
                            {upstreamDetectedModelsOmittedCount > 0
                              ? t('（共 {{total}} 个，省略 {{omit}} 个）', {
                                  total: upstreamDetectedModels.length,
                                  omit: upstreamDetectedModelsOmittedCount,
                                })
                              : t('（共 {{total}} 个）', {
                                  total: upstreamDetectedModels.length,
                                })}
                          </span>
                        </>
                      )}
                    </div>
                  </div>
                )}

                {/* Request Config Section */}
                <div className='py-3 border-b border-gray-100'>
                  <Text className='text-sm font-medium text-gray-500 mb-3 block'>
                    {t('请求配置')}
                  </Text>

                  <div
                    className='rounded-lg px-3 py-2'
                    style={{
                      backgroundColor: 'var(--semi-color-bg-0)',
                      border: '1px solid var(--semi-color-border)',
                    }}
                  >
                    <div className='flex items-start justify-between gap-3 flex-wrap'>
                      <div className='min-w-0 flex-1'>
                        <div className='flex items-center gap-2 flex-wrap'>
                          <IconGlobe size={15} />
                          <Text strong size='small'>
                            {t('上游请求策略')}
                          </Text>
                          <Tag
                            size='small'
                            color={headerProfilePolicyMeta.tagColor}
                          >
                            {headerProfilePolicyMeta.tagLabel}
                          </Tag>
                          {!paramOverrideMeta.isEmpty ? (
                            <Tag
                              size='small'
                              color={paramOverrideMeta.tagColor}
                            >
                              {paramOverrideMeta.tagLabel}
                            </Tag>
                          ) : null}
                          {requestHeaderAdvancedCount > 0 ? (
                            <Tag size='small' color='orange'>
                              {t('旧版待迁移')}
                            </Tag>
                          ) : null}
                          {!statusCodeMappingMeta.isEmpty ? (
                            <Tag
                              size='small'
                              color={statusCodeMappingMeta.tagColor}
                            >
                              {t('错误兼容已启用')}
                            </Tag>
                          ) : null}
                        </div>
                        <div className='mt-1'>
                          <Text type='tertiary' size='small'>
                            {requestPolicyOverviewText}
                          </Text>
                          <Text type='tertiary' size='small' className='block'>
                            {t(
                              '看不懂时保持默认即可；固定模式只用一个模板，轮询或随机模式可以添加多个模板。',
                            )}
                          </Text>
                        </div>
                      </div>
                      <Space wrap spacing={6}>
                        <Button
                          size='small'
                          type='primary'
                          theme={
                            headerProfileStrategy.enabled ? 'light' : 'solid'
                          }
                          onClick={() => openRequestPolicyModal(false, true)}
                        >
                          {headerProfileStrategy.enabled
                            ? headerProfileStrategy.mode === 'fixed'
                              ? t('更换模板')
                              : t('添加/管理模板')
                            : t('选择模板')}
                        </Button>
                        <Button
                          size='small'
                          type='tertiary'
                          theme='light'
                          onClick={openRequestPolicyAdvancedFromCard}
                        >
                          {t('高级设置')}
                        </Button>
                      </Space>
                    </div>
                  </div>
                  <Modal
                    title={t('上游请求策略')}
                    visible={requestPolicyModalVisible}
                    width={
                      isMobile
                        ? 'calc(100vw - 16px)'
                        : 'min(960px, calc(100vw - 24px))'
                    }
                    style={isMobile ? { margin: '8px auto' } : undefined}
                    onCancel={closeRequestPolicyModal}
                    bodyStyle={{
                      maxHeight: isMobile ? 'calc(100vh - 152px)' : '72vh',
                      overflowY: 'auto',
                      overflowX: 'hidden',
                      padding: isMobile ? '8px 0 4px' : undefined,
                      paddingTop: isMobile ? 8 : 12,
                    }}
                    footer={
                      <Button onClick={closeRequestPolicyModal}>
                        {t('完成')}
                      </Button>
                    }
                  >
                    <div className='flex flex-col gap-3 min-w-0'>
                      <Banner
                        type='info'
                        closeIcon={null}
                        description={
                          <div className='min-w-0'>
                            <Text strong size='small'>
                              {t(
                                '快速上手：通常选择一个客户端模板，需要轮换时可多选',
                              )}
                            </Text>
                            <Text
                              type='tertiary'
                              size='small'
                              className='block mt-1'
                            >
                              {t(
                                '默认是不修改请求。固定模式选择一个模板；轮询或随机模式可以选择多个模板并按策略使用。',
                              )}
                            </Text>
                          </div>
                        }
                      />
                      <div
                        className='rounded-lg p-3 w-full min-w-0'
                        data-channel-edit-focus-target={
                          CHANNEL_EDIT_FOCUS_TARGETS.HEADER_CONFIG
                        }
                        style={SOFT_SECTION_STYLE}
                      >
                        <HeaderProfileStrategySection
                          loading={headerProfilesLoading}
                          strategy={headerProfileStrategy}
                          selectedItems={selectedHeaderProfileItems}
                          profiles={allHeaderProfiles}
                          deletingProfileId={headerProfileDeletingId}
                          showLegacyBanner={shouldShowHeaderProfileLegacyBanner}
                          passthroughWarning=''
                          auxiliaryPolicyEnabled={
                            auxiliaryRequestHeaderPolicyEnabled
                          }
                          auxiliaryPolicyGlobalEnabled={
                            auxiliaryRequestHeaderPolicyGlobalEnabled
                          }
                          onAuxiliaryPolicyChange={(value) =>
                            handleChannelOtherSettingsChange(
                              'auxiliary_request_header_policy_enabled',
                              value,
                            )
                          }
                          requireCodexIdentity={
                            inputs.require_codex_dynamic_header_identity ===
                            true
                          }
                          onRequireCodexIdentityChange={(value) =>
                            handleChannelOtherSettingsChange(
                              'require_codex_dynamic_header_identity',
                              value,
                            )
                          }
                          onEnabledChange={handleHeaderProfileEnabledChange}
                          onModeChange={handleHeaderProfileModeChange}
                          onPassthroughModeChange={
                            handleHeaderProfilePassthroughModeChange
                          }
                          onToggleSelect={handleToggleHeaderProfile}
                          onRemoveSelected={handleRemoveSelectedHeaderProfile}
                          onClearSelected={handleClearSelectedHeaderProfiles}
                          onReorderSelected={
                            handleReorderSelectedHeaderProfiles
                          }
                          onCreateProfile={() => openHeaderProfileEditor(null)}
                          onEditProfile={openHeaderProfileEditor}
                          onDeleteProfile={handleDeleteHeaderProfile}
                          onImportLegacy={handleImportLegacyHeaderOverride}
                          openLibrarySignal={requestPolicyLibraryOpenSignal}
                          onOpenNestedModal={clearEditFocusFeedback}
                        />
                      </div>

                      <div className='min-w-0'>
                        <Text strong size='small'>
                          {t('高级设置（可选）')}
                        </Text>
                        <Text
                          type='tertiary'
                          size='small'
                          className='block mt-1'
                        >
                          {t(
                            '普通用户可以跳过。这里用于动态请求头透传、请求参数改写、旧版配置迁移和上游错误兼容。',
                          )}
                        </Text>
                      </div>
                      <Collapse
                        keepDOM
                        activeKey={requestPolicyAdvancedKeys}
                        onChange={(activeKey) =>
                          setRequestPolicyAdvancedKeys(
                            normalizeCollapseKeys(activeKey),
                          )
                        }
                        style={{ width: '100%' }}
                      >
                        <Collapse.Panel
                          itemKey='param-override-panel'
                          header={
                            <div className='flex items-center justify-between gap-2 flex-wrap w-full min-w-0'>
                              <div className='flex items-center gap-2 min-w-0'>
                                <IconCode size={15} />
                                <Text strong size='small'>
                                  {t('高级请求规则')}
                                </Text>
                              </div>
                              <Tag
                                size='small'
                                color={paramOverrideMeta.tagColor}
                              >
                                {paramOverrideMeta.tagLabel}
                              </Tag>
                            </div>
                          }
                        >
                          <div
                            className='px-1 py-1 min-w-0'
                            data-channel-edit-focus-target={
                              CHANNEL_EDIT_FOCUS_TARGETS.PARAM_OVERRIDE
                            }
                          >
                            <div
                              className={
                                isMobile
                                  ? 'flex flex-col gap-2 min-w-0'
                                  : 'flex items-start justify-between gap-3 flex-wrap'
                              }
                            >
                              <div className='min-w-0 flex-1'>
                                <Text type='tertiary' size='small'>
                                  {paramOverrideMeta.summary}
                                </Text>
                                <Text
                                  type='tertiary'
                                  size='small'
                                  className='block mt-1'
                                >
                                  {t(
                                    '仅当需要改写请求体字段、补齐上游参数，或透传 CLI 真实动态头时使用。',
                                  )}
                                </Text>
                              </div>
                              <Space
                                wrap
                                spacing={6}
                                style={
                                  isMobile
                                    ? {
                                        width: '100%',
                                        justifyContent: 'flex-start',
                                      }
                                    : undefined
                                }
                              >
                                {!paramOverrideMeta.isEmpty ? (
                                  <Tooltip
                                    position='topRight'
                                    content={
                                      <pre className='m-0 max-w-[520px] max-h-[260px] overflow-auto whitespace-pre-wrap break-all text-xs leading-5'>
                                        {paramOverrideMeta.preview}
                                      </pre>
                                    }
                                  >
                                    <Button size='small' type='tertiary'>
                                      {t('预览')}
                                    </Button>
                                  </Tooltip>
                                ) : null}
                                {!paramOverrideMeta.isEmpty ? (
                                  <Button
                                    size='small'
                                    type='tertiary'
                                    icon={<IconCopy />}
                                    onClick={copyParamOverrideJson}
                                  >
                                    {t('复制')}
                                  </Button>
                                ) : null}
                                <Button
                                  size='small'
                                  type='tertiary'
                                  icon={<IconCode size={14} />}
                                  onClick={() =>
                                    setParamOverrideEditorVisible(true)
                                  }
                                >
                                  {paramOverrideMeta.isEmpty
                                    ? t('配置')
                                    : t('编辑')}
                                </Button>
                                {!paramOverrideMeta.isEmpty ? (
                                  <Button
                                    size='small'
                                    type='tertiary'
                                    onClick={clearParamOverride}
                                  >
                                    {t('清空非 UA 规则')}
                                  </Button>
                                ) : null}
                              </Space>
                            </div>
                          </div>
                        </Collapse.Panel>

                        <Collapse.Panel
                          itemKey='status-code-panel'
                          header={
                            <div className='flex items-center justify-between gap-2 flex-wrap w-full min-w-0'>
                              <div className='flex items-center gap-2 min-w-0'>
                                <IconSetting size={15} />
                                <Text strong size='small'>
                                  {t('上游错误兼容')}
                                </Text>
                              </div>
                              <Tag
                                size='small'
                                color={statusCodeMappingMeta.tagColor}
                              >
                                {statusCodeMappingMeta.tagLabel}
                              </Tag>
                            </div>
                          }
                        >
                          <div className='px-1 py-1 min-w-0'>
                            <div
                              className={
                                isMobile
                                  ? 'flex flex-col gap-2 min-w-0'
                                  : 'flex items-start justify-between gap-3 flex-wrap'
                              }
                            >
                              <div className='min-w-0 flex-1'>
                                <Text type='tertiary' size='small'>
                                  {statusCodeMappingMeta.summary}
                                </Text>
                                <Text
                                  type='tertiary'
                                  size='small'
                                  className='block mt-1'
                                >
                                  {t(
                                    '仅当某些上游返回异常状态码导致本地误判时使用。默认关闭，不影响上游真实响应。',
                                  )}
                                </Text>
                              </div>
                              <Button
                                size='small'
                                type='tertiary'
                                theme='light'
                                style={
                                  isMobile
                                    ? { width: 'fit-content' }
                                    : undefined
                                }
                                onClick={() =>
                                  setStatusCodeMappingEditorVisible(true)
                                }
                              >
                                {statusCodeMappingMeta.isEmpty
                                  ? t('配置')
                                  : t('编辑')}
                              </Button>
                            </div>
                          </div>
                        </Collapse.Panel>

                        {hasHeaderOverrideDraft ? (
                          <Collapse.Panel
                            itemKey='legacy-header-panel'
                            header={
                              <div className='flex items-center justify-between gap-2 flex-wrap w-full min-w-0'>
                                <div className='flex items-center gap-2 min-w-0'>
                                  <IconSetting size={15} />
                                  <Text strong size='small'>
                                    {t('旧版 header_override 导入')}
                                  </Text>
                                </div>
                                <div className='flex items-center gap-1.5 flex-wrap'>
                                  <Tag size='small' color='grey'>
                                    {requestHeaderAdvancedSummary}
                                  </Tag>
                                  {requestHeaderAdvancedTags.map((label) => (
                                    <Tag key={label} size='small' color='blue'>
                                      {label}
                                    </Tag>
                                  ))}
                                </div>
                              </div>
                            }
                          >
                            <div className='px-1 py-1 min-w-0'>
                              <div
                                className={
                                  isMobile
                                    ? 'flex flex-col gap-2 min-w-0'
                                    : 'flex items-start justify-between gap-3 flex-wrap'
                                }
                              >
                                <div className='min-w-0 flex-1'>
                                  <Text type='tertiary' size='small'>
                                    {t(
                                      '仅在需要查看、清空或导入旧版 header_override 时配置',
                                    )}
                                  </Text>
                                </div>
                                <Button
                                  size='small'
                                  type='tertiary'
                                  style={
                                    isMobile
                                      ? { width: 'fit-content' }
                                      : undefined
                                  }
                                  onClick={openRequestHeaderAdvancedModal}
                                >
                                  {t('查看与编辑')}
                                </Button>
                              </div>
                            </div>
                          </Collapse.Panel>
                        ) : null}
                      </Collapse>
                    </div>
                  </Modal>
                  <Modal
                    title={t('旧版 header_override 导入')}
                    visible={requestHeaderAdvancedVisible}
                    width={
                      isMobile
                        ? 'calc(100vw - 16px)'
                        : 'min(860px, calc(100vw - 24px))'
                    }
                    style={isMobile ? { margin: '8px auto' } : undefined}
                    onCancel={() => setRequestHeaderAdvancedVisible(false)}
                    bodyStyle={{
                      maxHeight: isMobile ? 'calc(100vh - 152px)' : '72vh',
                      overflowY: 'auto',
                      overflowX: 'hidden',
                      padding: isMobile ? '8px 0 4px' : undefined,
                    }}
                    footer={
                      <Button
                        onClick={() => setRequestHeaderAdvancedVisible(false)}
                      >
                        {t('完成')}
                      </Button>
                    }
                  >
                    <div className='flex flex-col gap-4'>
                      <div>
                        <Text type='tertiary' size='small'>
                          {t(
                            '这里只处理历史 JSON 配置。新配置请使用客户端模板，避免在渠道里分散维护请求头。',
                          )}
                        </Text>
                      </div>
                      <Collapse
                        activeKey={requestHeaderAdvancedPanelKeys}
                        onChange={(activeKey) =>
                          setRequestHeaderAdvancedPanelKeys(
                            normalizeCollapseKeys(activeKey),
                          )
                        }
                      >
                        <Collapse.Panel
                          itemKey='header-override-panel'
                          header={
                            <div className='flex items-center gap-2 flex-wrap'>
                              <Text className='font-medium' size='small'>
                                {t('旧版 JSON 请求头覆盖')}
                              </Text>
                              <Tag
                                size='small'
                                color={
                                  hasHeaderOverrideDraft ? 'orange' : 'grey'
                                }
                              >
                                {hasHeaderOverrideDraft
                                  ? t('建议迁移')
                                  : t('未配置')}
                              </Tag>
                            </div>
                          }
                        >
                          <Form.TextArea
                            field='header_override'
                            label=' '
                            placeholder={
                              t(
                                '此项仅用于兼容旧版 header_override；新配置建议保存为请求头模板',
                              ) +
                              '\n' +
                              t('格式示例：') +
                              '\n{\n  "User-Agent": "Mozilla/5.0 ...",\n  "Authorization": "Bearer {api_key}"\n}'
                            }
                            autosize
                            onChange={(value) =>
                              handleInputChange('header_override', value)
                            }
                            extraText={
                              <div className='flex flex-col gap-1.5'>
                                <div className='flex gap-2 flex-wrap items-center'>
                                  <Button
                                    type='tertiary'
                                    theme='light'
                                    size='small'
                                    onClick={() =>
                                      handleInputChange(
                                        'header_override',
                                        JSON.stringify(
                                          {
                                            '*': true,
                                            're:^X-Trace-.*$': true,
                                            'X-Foo': '{client_header:X-Foo}',
                                            Authorization: 'Bearer {api_key}',
                                            'User-Agent':
                                              'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/148.0.0.0 Safari/537.36 Edg/148.0.3967.83',
                                          },
                                          null,
                                          2,
                                        ),
                                      )
                                    }
                                  >
                                    {t('填入旧版模板')}
                                  </Button>
                                  <Button
                                    type='tertiary'
                                    theme='light'
                                    size='small'
                                    onClick={() =>
                                      handleInputChange(
                                        'header_override',
                                        JSON.stringify({ '*': true }, null, 2),
                                      )
                                    }
                                  >
                                    {t('填入全量透传模板')}
                                  </Button>
                                  <Button
                                    type='tertiary'
                                    theme='light'
                                    size='small'
                                    onClick={() =>
                                      formatJsonField('header_override')
                                    }
                                  >
                                    {t('格式化')}
                                  </Button>
                                  <Button
                                    type='tertiary'
                                    theme='light'
                                    size='small'
                                    onClick={() =>
                                      handleInputChange('header_override', '')
                                    }
                                  >
                                    {t('清空')}
                                  </Button>
                                  {hasHeaderOverrideDraft && (
                                    <Button
                                      type='warning'
                                      theme='light'
                                      size='small'
                                      onClick={handleImportLegacyHeaderOverride}
                                    >
                                      {t('导入为请求头模板')}
                                    </Button>
                                  )}
                                </div>
                                <Text type='tertiary' size='small'>
                                  {t(
                                    '支持变量：渠道密钥 {{value}}；建议保存为请求头模板后在主区域选择',
                                    {
                                      value: '{api_key}',
                                    },
                                  )}
                                </Text>
                              </div>
                            }
                            showClear
                          />
                        </Collapse.Panel>
                      </Collapse>
                    </div>
                  </Modal>
                </div>

                <Modal
                  title={t('上游错误兼容')}
                  visible={statusCodeMappingEditorVisible}
                  width='min(760px, calc(100vw - 24px))'
                  onCancel={() => setStatusCodeMappingEditorVisible(false)}
                  bodyStyle={{
                    maxHeight: '72vh',
                    overflowY: 'auto',
                  }}
                  footer={
                    <Button
                      onClick={() => setStatusCodeMappingEditorVisible(false)}
                    >
                      {t('完成')}
                    </Button>
                  }
                >
                  <JSONEditor
                    key={`status_code_mapping-${isEdit ? channelId : 'new'}`}
                    field='status_code_mapping'
                    label={t('状态码兼容规则')}
                    placeholder={
                      t(
                        '仅当上游返回异常状态码导致本地误判时使用。键为上游原状态码，值为本地按哪个状态码判断；不会修改返回给客户端的真实响应。例如：',
                      ) +
                      '\n' +
                      JSON.stringify(STATUS_CODE_MAPPING_EXAMPLE, null, 2)
                    }
                    value={inputs.status_code_mapping || ''}
                    onChange={(value) =>
                      handleInputChange('status_code_mapping', value)
                    }
                    template={STATUS_CODE_MAPPING_EXAMPLE}
                    templateLabel={t('填入模板')}
                    editorType='keyValue'
                    formApi={formApiRef.current}
                    extraText={t(
                      '默认关闭。仅影响本地错误判断和重试选择，不修改上游真实响应。',
                    )}
                  />
                </Modal>

                {/* Channel Behavior Section */}
                <div className='py-3 border-b border-gray-100'>
                  <Text className='text-sm font-medium text-gray-500 mb-3 block'>
                    {t('渠道行为')}
                  </Text>

                  <Form.Input
                    field='tag'
                    label={t('渠道标签')}
                    placeholder={t('渠道标签')}
                    showClear
                    onChange={(value) => handleInputChange('tag', value)}
                  />
                  <Form.TextArea
                    field='remark'
                    label={t('备注')}
                    placeholder={t('请输入备注（仅管理员可见）')}
                    maxLength={255}
                    showClear
                    onChange={(value) => handleInputChange('remark', value)}
                  />

                  <Row gutter={12}>
                    <Col span={12}>
                      <Form.InputNumber
                        field='priority'
                        label={t('渠道优先级')}
                        placeholder={t('渠道优先级')}
                        min={0}
                        disabled={legacyRouteFieldsReadOnly}
                        onNumberChange={(value) =>
                          handleInputChange('priority', value)
                        }
                        style={{ width: '100%' }}
                      />
                    </Col>
                    <Col span={12}>
                      <Form.InputNumber
                        field='weight'
                        label={t('渠道权重')}
                        placeholder={t('渠道权重')}
                        min={0}
                        disabled={legacyRouteFieldsReadOnly}
                        onNumberChange={(value) =>
                          handleInputChange('weight', value)
                        }
                        style={{ width: '100%' }}
                      />
                    </Col>
                    <Col span={12}>
                      <Form.InputNumber
                        field='max_concurrency'
                        label={t('最大并发')}
                        placeholder={t('最大并发')}
                        min={0}
                        step={1}
                        onNumberChange={(value) =>
                          handleInputChange(
                            'max_concurrency',
                            Number.isFinite(Number(value))
                              ? Math.max(0, Math.trunc(Number(value)))
                              : 0,
                          )
                        }
                        style={{ width: '100%' }}
                      />
                      <Text type='tertiary' size='small'>
                        {t('0 表示不限')}
                      </Text>
                    </Col>
                  </Row>
                  {legacyRouteFieldsReadOnly ? (
                    <Text type='tertiary' size='small'>
                      {t(
                        '新路由模式下 priority/weight 请在路由 Scope 工作台调整。',
                      )}
                    </Text>
                  ) : null}

                  {inputs.type === 1 && (
                    <>
                      <div className='mt-4 mb-2 text-sm font-medium text-gray-700'>
                        {t('字段透传控制')}
                      </div>
                      <Form.Switch
                        field='allow_service_tier'
                        label={t('允许 service_tier 透传')}
                        checkedText={t('开')}
                        uncheckedText={t('关')}
                        onChange={(value) =>
                          handleChannelOtherSettingsChange(
                            'allow_service_tier',
                            value,
                          )
                        }
                        extraText={t(
                          'service_tier 字段用于指定服务层级，允许透传可能导致实际计费高于预期。默认关闭以避免额外费用',
                        )}
                      />
                      <Form.Switch
                        field='disable_store'
                        label={t('禁用 store 透传')}
                        checkedText={t('开')}
                        uncheckedText={t('关')}
                        onChange={(value) =>
                          handleChannelOtherSettingsChange(
                            'disable_store',
                            value,
                          )
                        }
                        extraText={t(
                          'store 字段用于授权 OpenAI 存储请求数据以评估和优化产品。默认关闭，开启后可能导致 Codex 无法正常使用',
                        )}
                      />
                      <Form.Switch
                        field='allow_safety_identifier'
                        label={t('允许 safety_identifier 透传')}
                        checkedText={t('开')}
                        uncheckedText={t('关')}
                        onChange={(value) =>
                          handleChannelOtherSettingsChange(
                            'allow_safety_identifier',
                            value,
                          )
                        }
                        extraText={t(
                          'safety_identifier 字段用于帮助 OpenAI 识别可能违反使用政策的应用程序用户。默认关闭以保护用户隐私',
                        )}
                      />
                      <Form.Switch
                        field='allow_include_obfuscation'
                        label={t(
                          '允许 stream_options.include_obfuscation 透传',
                        )}
                        checkedText={t('开')}
                        uncheckedText={t('关')}
                        onChange={(value) =>
                          handleChannelOtherSettingsChange(
                            'allow_include_obfuscation',
                            value,
                          )
                        }
                        extraText={t(
                          'include_obfuscation 用于控制 Responses 流混淆字段。默认关闭以避免客户端关闭该安全保护',
                        )}
                      />
                    </>
                  )}

                  {inputs.type === 14 && (
                    <>
                      <div className='mt-4 mb-2 text-sm font-medium text-gray-700'>
                        {t('字段透传控制')}
                      </div>
                      <Form.Switch
                        field='allow_service_tier'
                        label={t('允许 service_tier 透传')}
                        checkedText={t('开')}
                        uncheckedText={t('关')}
                        onChange={(value) =>
                          handleChannelOtherSettingsChange(
                            'allow_service_tier',
                            value,
                          )
                        }
                        extraText={t(
                          'service_tier 字段用于指定服务层级，允许透传可能导致实际计费高于预期。默认关闭以避免额外费用',
                        )}
                      />
                      <Form.Switch
                        field='allow_inference_geo'
                        label={t('允许 inference_geo 透传')}
                        checkedText={t('开')}
                        uncheckedText={t('关')}
                        onChange={(value) =>
                          handleChannelOtherSettingsChange(
                            'allow_inference_geo',
                            value,
                          )
                        }
                        extraText={t(
                          'inference_geo 字段用于控制 Claude 数据驻留推理区域。默认关闭以避免未经授权透传地域信息',
                        )}
                      />
                      <Form.Switch
                        field='allow_speed'
                        label={t('允许 speed 透传')}
                        checkedText={t('开')}
                        uncheckedText={t('关')}
                        onChange={(value) =>
                          handleChannelOtherSettingsChange('allow_speed', value)
                        }
                        extraText={t(
                          'speed 字段用于控制 Claude 推理速度模式。默认关闭以避免意外切换到 fast 模式',
                        )}
                      />
                    </>
                  )}
                </div>

                {/* Extra Settings Section */}
                <div className='pt-3'>
                  <Text className='text-sm font-medium text-gray-500 mb-3 block'>
                    {t('额外设置')}
                  </Text>

                  {inputs.type === 14 && (
                    <Form.Switch
                      field='claude_beta_query'
                      label={t('Claude 强制 beta=true')}
                      checkedText={t('开')}
                      uncheckedText={t('关')}
                      onChange={(value) =>
                        handleChannelOtherSettingsChange(
                          'claude_beta_query',
                          value,
                        )
                      }
                      extraText={t(
                        '开启后，该渠道请求 Claude 时将强制追加 ?beta=true（无需客户端手动传参）',
                      )}
                    />
                  )}

                  {inputs.type === 1 && (
                    <Form.Switch
                      field='force_format'
                      label={t('强制格式化')}
                      checkedText={t('开')}
                      uncheckedText={t('关')}
                      onChange={(value) =>
                        handleChannelSettingsChange('force_format', value)
                      }
                      extraText={t(
                        '强制将响应格式化为 OpenAI 标准格式（只适用于OpenAI渠道类型）',
                      )}
                    />
                  )}

                  <Form.Switch
                    field='thinking_to_content'
                    label={t('思考内容转换')}
                    checkedText={t('开')}
                    uncheckedText={t('关')}
                    onChange={(value) =>
                      handleChannelSettingsChange('thinking_to_content', value)
                    }
                    extraText={t(
                      '将 reasoning_content 转换为 <think> 标签拼接到内容中',
                    )}
                  />
                  <Form.Switch
                    field='pass_through_body_enabled'
                    label={t('透传请求体')}
                    checkedText={t('开')}
                    uncheckedText={t('关')}
                    onChange={(value) =>
                      handleChannelSettingsChange(
                        'pass_through_body_enabled',
                        value,
                      )
                    }
                    extraText={t('启用请求体透传功能')}
                  />
                  <Form.Switch
                    field='repair_tool_history'
                    label={t('修复工具历史')}
                    checkedText={t('开')}
                    uncheckedText={t('关')}
                    onChange={(value) =>
                      handleChannelSettingsChange('repair_tool_history', value)
                    }
                    extraText={t(
                      '丢弃没有工具回复的工具调用，以及没有对应调用的工具回复',
                    )}
                  />

                  <div
                    data-channel-edit-focus-target={
                      CHANNEL_EDIT_FOCUS_TARGETS.PROXY
                    }
                  >
                    <Form.Input
                      field='proxy'
                      label={t('代理地址')}
                      placeholder={t('例如: socks5://user:pass@host:port')}
                      onChange={(value) =>
                        handleChannelSettingsChange('proxy', value)
                      }
                      showClear
                      extraText={t('用于配置网络代理，支持 socks5 协议')}
                    />
                  </div>

                  <Form.TextArea
                    field='system_prompt'
                    label={t('系统提示词')}
                    placeholder={t(
                      '输入系统提示词，用户的系统提示词将优先于此设置',
                    )}
                    onChange={(value) =>
                      handleChannelSettingsChange('system_prompt', value)
                    }
                    autosize
                    showClear
                    extraText={t(
                      '用户优先：如果用户在请求中指定了系统提示词，将优先使用用户的设置',
                    )}
                  />
                  <Form.Switch
                    field='system_prompt_override'
                    label={t('系统提示词拼接')}
                    checkedText={t('开')}
                    uncheckedText={t('关')}
                    onChange={(value) =>
                      handleChannelSettingsChange(
                        'system_prompt_override',
                        value,
                      )
                    }
                    extraText={t(
                      '如果用户请求中包含系统提示词，则使用此设置拼接到用户的系统提示词前面',
                    )}
                  />
                </div>
              </div>
            );

            return (
              <>
                <Spin spinning={loading}>
                  <div className='p-2 space-y-3' ref={formContainerRef}>
                    {!isEdit && clipboardConfig && (
                      <Banner
                        type='info'
                        className='ec-dbcd0a3c01b55203'
                        description={
                          <div className='flex items-center justify-between gap-2'>
                            <span>{t('检测到剪贴板中的连接信息')}</span>
                            <div className='flex gap-1'>
                              <Button
                                size='small'
                                theme='solid'
                                type='primary'
                                onClick={() =>
                                  applyClipboardConfig(clipboardConfig)
                                }
                              >
                                {t('自动填入')}
                              </Button>
                              <Button
                                size='small'
                                type='tertiary'
                                onClick={() => setClipboardConfig(null)}
                              >
                                {t('忽略')}
                              </Button>
                            </div>
                          </div>
                        }
                      />
                    )}
                    {/* Core Configuration Card - Always Visible */}
                    <Card className='!rounded-2xl shadow-sm border-0'>
                      {/* Header */}
                      <div className='flex items-center mb-4'>
                        <Avatar
                          size='small'
                          color='blue'
                          className='mr-2 shadow-md'
                        >
                          <IconServer size={16} />
                        </Avatar>
                        <div>
                          <Text className='text-lg font-medium'>
                            {t('核心配置')}
                          </Text>
                          <div className='text-xs text-gray-600'>
                            {t('创建渠道所需的基本信息')}
                          </div>
                        </div>
                      </div>

                      {isIonetChannel && (
                        <Banner
                          type='info'
                          closeIcon={null}
                          className='mb-4 rounded-xl'
                          description={t(
                            '此渠道由 IO.NET 自动同步，类型、密钥和 API 地址已锁定。',
                          )}
                        >
                          <Space>
                            {ionetMetadata?.deployment_id && (
                              <Button
                                size='small'
                                theme='light'
                                type='primary'
                                icon={<IconGlobe />}
                                onClick={handleOpenIonetDeployment}
                              >
                                {t('查看关联部署')}
                              </Button>
                            )}
                          </Space>
                        </Banner>
                      )}

                      <div className='semi-form-field'>
                        <div
                          id='type-label'
                          className='semi-form-field-label semi-form-field-label-left semi-form-field-label-required'
                        >
                          <div className='semi-form-field-label-text'>
                            {t('类型')}
                          </div>
                        </div>
                        <Form.Select
                          field='type'
                          noLabel
                          aria-labelledby='type-label'
                          aria-label={t('类型')}
                          placeholder={t('请选择渠道类型')}
                          rules={[
                            { required: true, message: t('请选择渠道类型') },
                          ]}
                          optionList={channelOptionList}
                          style={{ width: '100%' }}
                          filter={selectFilter}
                          autoClearSearchValue={false}
                          searchPosition='dropdown'
                          onSearch={(value) => setChannelSearchValue(value)}
                          renderOptionItem={renderChannelOption}
                          onChange={(value) => handleInputChange('type', value)}
                          disabled={isIonetLocked}
                        />
                      </div>

                      {inputs.type === 57 && (
                        <Banner
                          type='warning'
                          closeIcon={null}
                          className='mb-4 rounded-xl'
                          description={t(
                            '免责声明：仅限个人使用，请勿分发或共享任何凭证。该渠道存在前置条件与使用门槛，请在充分了解流程与风险后使用，并遵守 OpenAI 的相关条款与政策。相关凭证与配置仅限接入 Codex CLI 使用，不适用于其他客户端、平台或渠道。',
                          )}
                        />
                      )}

                      {inputs.type === 20 && (
                        <Form.Switch
                          field='is_enterprise_account'
                          label={t('是否为企业账户')}
                          checkedText={t('是')}
                          uncheckedText={t('否')}
                          onChange={(value) => {
                            setIsEnterpriseAccount(value);
                            handleInputChange('is_enterprise_account', value);
                          }}
                          extraText={t(
                            '企业账户为特殊返回格式，需要特殊处理，如果非企业账户，请勿勾选',
                          )}
                          initValue={inputs.is_enterprise_account}
                        />
                      )}

                      <Form.Input
                        field='name'
                        label={t('名称')}
                        placeholder={t('请为渠道命名')}
                        rules={[{ required: true, message: t('请为渠道命名') }]}
                        showClear
                        onChange={(value) => handleInputChange('name', value)}
                        autoComplete='new-password'
                      />

                      {inputs.type === 33 && (
                        <>
                          <Form.Select
                            field='aws_key_type'
                            label={t('密钥格式')}
                            placeholder={t('请选择密钥格式')}
                            optionList={[
                              {
                                label: 'AccessKey / SecretAccessKey',
                                value: 'ak_sk',
                              },
                              { label: 'API Key', value: 'api_key' },
                            ]}
                            style={{ width: '100%' }}
                            value={inputs.aws_key_type || 'ak_sk'}
                            onChange={(value) => {
                              handleChannelOtherSettingsChange(
                                'aws_key_type',
                                value,
                              );
                            }}
                            extraText={t(
                              'AK/SK 模式：使用 AccessKey 和 SecretAccessKey；API Key 模式：使用 API Key',
                            )}
                          />
                        </>
                      )}

                      {inputs.type === 41 && (
                        <Form.Select
                          field='vertex_key_type'
                          label={t('密钥格式')}
                          placeholder={t('请选择密钥格式')}
                          optionList={[
                            { label: 'JSON', value: 'json' },
                            { label: 'API Key', value: 'api_key' },
                          ]}
                          style={{ width: '100%' }}
                          value={inputs.vertex_key_type || 'json'}
                          onChange={(value) => {
                            // 更新设置中的 vertex_key_type
                            handleChannelOtherSettingsChange(
                              'vertex_key_type',
                              value,
                            );
                            // 切换为 api_key 时，关闭批量与手动/文件切换，并清理已选文件
                            if (value === 'api_key') {
                              setBatch(false);
                              setUseManualInput(false);
                              setVertexKeys([]);
                              setVertexFileList([]);
                              if (formApiRef.current) {
                                formApiRef.current.setValue('vertex_files', []);
                              }
                            }
                          }}
                          extraText={
                            inputs.vertex_key_type === 'api_key'
                              ? t('API Key 模式下不支持批量创建')
                              : t('JSON 模式支持手动输入或上传服务账号 JSON')
                          }
                        />
                      )}
                      {batch ? (
                        inputs.type === 41 &&
                        (inputs.vertex_key_type || 'json') === 'json' ? (
                          <Form.Upload
                            field='vertex_files'
                            label={t('密钥文件 (.json)')}
                            accept='.json'
                            multiple
                            draggable
                            dragIcon={<IconBolt />}
                            dragMainText={t('点击上传文件或拖拽文件到这里')}
                            dragSubText={t('仅支持 JSON 文件，支持多文件')}
                            style={{ marginTop: 10 }}
                            uploadTrigger='custom'
                            beforeUpload={() => false}
                            onChange={handleVertexUploadChange}
                            fileList={vertexFileList}
                            rules={
                              isEdit
                                ? []
                                : [
                                    {
                                      required: true,
                                      message: t('请上传密钥文件'),
                                    },
                                  ]
                            }
                            extraText={batchExtra}
                          />
                        ) : (
                          <Form.TextArea
                            field='key'
                            label={t('密钥')}
                            placeholder={
                              inputs.type === 33
                                ? inputs.aws_key_type === 'api_key'
                                  ? t(
                                      '请输入 API Key，一行一个，格式：APIKey|Region',
                                    )
                                  : t(
                                      '请输入密钥，一行一个，格式：AccessKey|SecretAccessKey|Region',
                                    )
                                : t('请输入密钥，一行一个')
                            }
                            rules={
                              isEdit
                                ? []
                                : [{ required: true, message: t('请输入密钥') }]
                            }
                            autosize
                            autoComplete='new-password'
                            onChange={(value) =>
                              handleInputChange('key', value)
                            }
                            disabled={isIonetLocked}
                            extraText={
                              <div className='flex items-center gap-2 flex-wrap'>
                                {isEdit &&
                                  isMultiKeyChannel &&
                                  keyMode === 'append' && (
                                    <Text type='warning' size='small'>
                                      {t(
                                        '追加模式：新密钥将添加到现有密钥列表的末尾',
                                      )}
                                    </Text>
                                  )}
                                {isEdit && (
                                  <Button
                                    size='small'
                                    type='primary'
                                    theme='outline'
                                    onClick={handleShow2FAModal}
                                  >
                                    {t('查看密钥')}
                                  </Button>
                                )}
                                {batchExtra}
                              </div>
                            }
                            showClear
                          />
                        )
                      ) : (
                        <>
                          {inputs.type === 57 ? (
                            <>
                              <Form.TextArea
                                field='key'
                                label={
                                  isEdit
                                    ? t(
                                        '密钥（编辑模式下，保存的密钥不会显示）',
                                      )
                                    : t('密钥')
                                }
                                placeholder={
                                  t('请输入 JSON 格式的 OAuth 凭据，例如：') +
                                  '\n{\n  "access_token": "...",\n  "account_id": "..." \n}'
                                }
                                rules={
                                  isEdit
                                    ? []
                                    : [
                                        {
                                          required: true,
                                          message: t('请输入密钥'),
                                        },
                                      ]
                                }
                                autoComplete='new-password'
                                onChange={(value) =>
                                  handleInputChange('key', value)
                                }
                                disabled={isIonetLocked}
                                extraText={
                                  <div className='flex flex-col gap-2'>
                                    <Text type='tertiary' size='small'>
                                      {t(
                                        '仅支持 JSON 对象，必须包含 access_token 与 account_id',
                                      )}
                                    </Text>

                                    <Space wrap spacing='tight'>
                                      <Button
                                        size='small'
                                        type='primary'
                                        theme='outline'
                                        onClick={() =>
                                          setCodexOAuthModalVisible(true)
                                        }
                                        disabled={isIonetLocked}
                                      >
                                        {t('Codex 授权')}
                                      </Button>
                                      {isEdit && (
                                        <Button
                                          size='small'
                                          type='primary'
                                          theme='outline'
                                          onClick={handleRefreshCodexCredential}
                                          loading={codexCredentialRefreshing}
                                          disabled={isIonetLocked}
                                        >
                                          {t('刷新凭证')}
                                        </Button>
                                      )}
                                      <Button
                                        size='small'
                                        type='primary'
                                        theme='outline'
                                        onClick={() => formatJsonField('key')}
                                        disabled={isIonetLocked}
                                      >
                                        {t('格式化')}
                                      </Button>
                                      {isEdit && (
                                        <Button
                                          size='small'
                                          type='primary'
                                          theme='outline'
                                          onClick={handleShow2FAModal}
                                          disabled={isIonetLocked}
                                        >
                                          {t('查看密钥')}
                                        </Button>
                                      )}
                                      {batchExtra}
                                    </Space>
                                  </div>
                                }
                                autosize
                                showClear
                              />

                              {codexOAuthModalVisible ? (
                                <Suspense fallback={null}>
                                  <CodexOAuthModal
                                    visible={codexOAuthModalVisible}
                                    onCancel={() =>
                                      setCodexOAuthModalVisible(false)
                                    }
                                    onSuccess={handleCodexOAuthGenerated}
                                  />
                                </Suspense>
                              ) : null}
                            </>
                          ) : inputs.type === 41 &&
                            (inputs.vertex_key_type || 'json') === 'json' ? (
                            <>
                              {!batch && (
                                <div className='flex items-center justify-between mb-3'>
                                  <Text className='text-sm font-medium'>
                                    {t('密钥输入方式')}
                                  </Text>
                                  <Space>
                                    <Button
                                      size='small'
                                      type={
                                        !useManualInput ? 'primary' : 'tertiary'
                                      }
                                      onClick={() => {
                                        setUseManualInput(false);
                                        // 切换到文件上传模式时清空手动输入的密钥
                                        if (formApiRef.current) {
                                          formApiRef.current.setValue(
                                            'key',
                                            '',
                                          );
                                        }
                                        handleInputChange('key', '');
                                      }}
                                    >
                                      {t('文件上传')}
                                    </Button>
                                    <Button
                                      size='small'
                                      type={
                                        useManualInput ? 'primary' : 'tertiary'
                                      }
                                      onClick={() => {
                                        setUseManualInput(true);
                                        // 切换到手动输入模式时清空文件上传相关状态
                                        setVertexKeys([]);
                                        setVertexFileList([]);
                                        if (formApiRef.current) {
                                          formApiRef.current.setValue(
                                            'vertex_files',
                                            [],
                                          );
                                        }
                                        setInputs((prev) => ({
                                          ...prev,
                                          vertex_files: [],
                                        }));
                                      }}
                                    >
                                      {t('手动输入')}
                                    </Button>
                                  </Space>
                                </div>
                              )}

                              {batch && (
                                <Banner
                                  type='info'
                                  description={t(
                                    '批量创建模式下仅支持文件上传，不支持手动输入',
                                  )}
                                  className='!rounded-lg mb-3'
                                />
                              )}

                              {useManualInput && !batch ? (
                                <Form.TextArea
                                  field='key'
                                  label={
                                    isEdit
                                      ? t(
                                          '密钥（编辑模式下，保存的密钥不会显示）',
                                        )
                                      : t('密钥')
                                  }
                                  placeholder={
                                    t('请输入 JSON 格式的密钥内容，例如：') +
                                    '\n{\n  "type": "service_account",\n  "project_id": "your-project-id",\n  "private_key_id": "...",\n  "private_key": "...",\n  "client_email": "...",\n  "client_id": "...",\n  "auth_uri": "...",\n  "token_uri": "...",\n  "auth_provider_x509_cert_url": "...",\n  "client_x509_cert_url": "..."\n}'
                                  }
                                  rules={
                                    isEdit
                                      ? []
                                      : [
                                          {
                                            required: true,
                                            message: t('请输入密钥'),
                                          },
                                        ]
                                  }
                                  autoComplete='new-password'
                                  onChange={(value) =>
                                    handleInputChange('key', value)
                                  }
                                  extraText={
                                    <div className='flex items-center gap-2'>
                                      <Text type='tertiary' size='small'>
                                        {t('请输入完整的 JSON 格式密钥内容')}
                                      </Text>
                                      {isEdit &&
                                        isMultiKeyChannel &&
                                        keyMode === 'append' && (
                                          <Text type='warning' size='small'>
                                            {t(
                                              '追加模式：新密钥将添加到现有密钥列表的末尾',
                                            )}
                                          </Text>
                                        )}
                                      {isEdit && (
                                        <Button
                                          size='small'
                                          type='primary'
                                          theme='outline'
                                          onClick={handleShow2FAModal}
                                        >
                                          {t('查看密钥')}
                                        </Button>
                                      )}
                                      {batchExtra}
                                    </div>
                                  }
                                  autosize
                                  showClear
                                />
                              ) : (
                                <Form.Upload
                                  field='vertex_files'
                                  label={t('密钥文件 (.json)')}
                                  accept='.json'
                                  draggable
                                  dragIcon={<IconBolt />}
                                  dragMainText={t(
                                    '点击上传文件或拖拽文件到这里',
                                  )}
                                  dragSubText={t('仅支持 JSON 文件')}
                                  style={{ marginTop: 10 }}
                                  uploadTrigger='custom'
                                  beforeUpload={() => false}
                                  onChange={handleVertexUploadChange}
                                  fileList={vertexFileList}
                                  rules={
                                    isEdit
                                      ? []
                                      : [
                                          {
                                            required: true,
                                            message: t('请上传密钥文件'),
                                          },
                                        ]
                                  }
                                  extraText={batchExtra}
                                />
                              )}
                            </>
                          ) : (
                            <Form.Input
                              field='key'
                              label={
                                isEdit
                                  ? t('密钥（编辑模式下，保存的密钥不会显示）')
                                  : t('密钥')
                              }
                              placeholder={
                                inputs.type === 33
                                  ? inputs.aws_key_type === 'api_key'
                                    ? t('请输入 API Key，格式：APIKey|Region')
                                    : t(
                                        '按照如下格式输入：AccessKey|SecretAccessKey|Region',
                                      )
                                  : type2secretPrompt(t, inputs.type)
                              }
                              rules={
                                isEdit
                                  ? []
                                  : [
                                      {
                                        required: true,
                                        message: t('请输入密钥'),
                                      },
                                    ]
                              }
                              autoComplete='new-password'
                              onChange={(value) =>
                                handleInputChange('key', value)
                              }
                              extraText={
                                <div className='flex items-center gap-2'>
                                  {isEdit &&
                                    isMultiKeyChannel &&
                                    keyMode === 'append' && (
                                      <Text type='warning' size='small'>
                                        {t(
                                          '追加模式：新密钥将添加到现有密钥列表的末尾',
                                        )}
                                      </Text>
                                    )}
                                  {isEdit && (
                                    <Button
                                      size='small'
                                      type='primary'
                                      theme='outline'
                                      onClick={handleShow2FAModal}
                                    >
                                      {t('查看密钥')}
                                    </Button>
                                  )}
                                  {batchExtra}
                                </div>
                              }
                              showClear
                            />
                          )}
                        </>
                      )}

                      {isEdit && isMultiKeyChannel && (
                        <Form.Select
                          field='key_mode'
                          label={t('密钥更新模式')}
                          placeholder={t('请选择密钥更新模式')}
                          optionList={[
                            { label: t('追加到现有密钥'), value: 'append' },
                            { label: t('覆盖现有密钥'), value: 'replace' },
                          ]}
                          style={{ width: '100%' }}
                          value={keyMode}
                          onChange={(value) => setKeyMode(value)}
                          extraText={
                            <Text type='tertiary' size='small'>
                              {keyMode === 'replace'
                                ? t('覆盖模式：将完全替换现有的所有密钥')
                                : t('追加模式：将新密钥添加到现有密钥列表末尾')}
                            </Text>
                          }
                        />
                      )}
                      {batch && multiToSingle && (
                        <>
                          <Form.Select
                            field='multi_key_mode'
                            label={t('密钥聚合模式')}
                            placeholder={t('请选择多密钥使用策略')}
                            optionList={[
                              { label: t('随机'), value: 'random' },
                              { label: t('轮询'), value: 'polling' },
                            ]}
                            style={{ width: '100%' }}
                            value={inputs.multi_key_mode || 'random'}
                            onChange={(value) => {
                              setMultiKeyMode(value);
                              handleInputChange('multi_key_mode', value);
                            }}
                          />
                          {inputs.multi_key_mode === 'polling' && (
                            <Banner
                              type='warning'
                              description={t(
                                '轮询模式必须搭配Redis和内存缓存功能使用，否则性能将大幅降低，并且无法实现轮询功能',
                              )}
                              className='!rounded-lg mt-2'
                            />
                          )}
                        </>
                      )}

                      {inputs.type === 18 && (
                        <Form.Input
                          field='other'
                          label={t('模型版本')}
                          placeholder={t(
                            '请输入星火大模型版本，注意是接口地址中的版本号，例如：v2.1',
                          )}
                          onChange={(value) =>
                            handleInputChange('other', value)
                          }
                          showClear
                        />
                      )}

                      {inputs.type === 41 && (
                        <JSONEditor
                          key={`region-${isEdit ? channelId : 'new'}`}
                          field='other'
                          label={t('部署地区')}
                          placeholder={
                            t(
                              '请输入部署地区，例如：us-central1\n支持使用模型映射格式',
                            ) +
                            '\n{\n    "default": "us-central1",\n    "claude-3-5-sonnet-20240620": "europe-west1"\n}'
                          }
                          value={inputs.other || ''}
                          onChange={(value) =>
                            handleInputChange('other', value)
                          }
                          rules={[
                            { required: true, message: t('请填写部署地区') },
                          ]}
                          template={REGION_EXAMPLE}
                          templateLabel={t('填入模板')}
                          editorType='region'
                          formApi={formApiRef.current}
                          extraText={t('设置默认地区和特定模型的专用地区')}
                        />
                      )}

                      {inputs.type === 21 && (
                        <Form.Input
                          field='other'
                          label={t('知识库 ID')}
                          placeholder={t('请输入知识库 ID，例如：123456')}
                          onChange={(value) =>
                            handleInputChange('other', value)
                          }
                          showClear
                        />
                      )}

                      {inputs.type === 39 && (
                        <Form.Input
                          field='other'
                          label='Account ID'
                          placeholder={t(
                            '请输入Account ID，例如：d6b5da8hk1awo8nap34ube6gh',
                          )}
                          onChange={(value) =>
                            handleInputChange('other', value)
                          }
                          showClear
                        />
                      )}

                      {inputs.type === 49 && (
                        <Form.Input
                          field='other'
                          label={t('智能体ID')}
                          placeholder={t('请输入智能体ID，例如：7342866812345')}
                          onChange={(value) =>
                            handleInputChange('other', value)
                          }
                          showClear
                        />
                      )}

                      {inputs.type === 1 && (
                        <Form.Input
                          field='openai_organization'
                          label={t('组织')}
                          placeholder={t('请输入组织org-xxx')}
                          showClear
                          helpText={t('组织，不填则为默认组织')}
                          onChange={(value) =>
                            handleInputChange('openai_organization', value)
                          }
                        />
                      )}

                      {/* API Configuration Section */}
                      {showApiConfigCard && (
                        <div onClick={handleApiConfigSecretClick}>
                          {inputs.type === 40 && (
                            <Banner
                              type='info'
                              description={
                                <Space wrap align='center'>
                                  <Text strong>
                                    {SILICONFLOW_PROVIDER_NAME}
                                  </Text>
                                  <Text type='tertiary' size='small'>
                                    {t('官方服务入口')}
                                  </Text>
                                  <Button
                                    size='small'
                                    type='tertiary'
                                    onClick={() =>
                                      window.open(
                                        'https://www.siliconflow.cn',
                                        '_blank',
                                        'noopener,noreferrer',
                                      )
                                    }
                                  >
                                    {t('官方网站')}
                                  </Button>
                                  <Button
                                    size='small'
                                    type='tertiary'
                                    onClick={() =>
                                      window.open(
                                        'https://docs.siliconflow.cn',
                                        '_blank',
                                        'noopener,noreferrer',
                                      )
                                    }
                                  >
                                    {t('官方文档')}
                                  </Button>
                                </Space>
                              }
                              className='!rounded-lg'
                            />
                          )}

                          {inputs.type === 3 && (
                            <>
                              <Banner
                                type='warning'
                                description={t(
                                  '2025年5月10日后添加的渠道，不需要再在部署的时候移除模型名称中的"."',
                                )}
                                className='!rounded-lg'
                              />
                              <div>
                                <Form.Input
                                  field='base_url'
                                  label='AZURE_OPENAI_ENDPOINT'
                                  placeholder={t(
                                    '请输入 AZURE_OPENAI_ENDPOINT，例如：https://docs-test-001.openai.azure.com',
                                  )}
                                  onChange={(value) =>
                                    handleInputChange('base_url', value)
                                  }
                                  showClear
                                  disabled={isIonetLocked}
                                />
                              </div>
                              <div>
                                <Form.Input
                                  field='other'
                                  label={t('默认 API 版本')}
                                  placeholder={t(
                                    '请输入默认 API 版本，例如：2025-04-01-preview',
                                  )}
                                  onChange={(value) =>
                                    handleInputChange('other', value)
                                  }
                                  showClear
                                />
                              </div>
                              <div>
                                <Form.Input
                                  field='azure_responses_version'
                                  label={t(
                                    '默认 Responses API 版本，为空则使用上方版本',
                                  )}
                                  placeholder={t('例如：preview')}
                                  onChange={(value) =>
                                    handleChannelOtherSettingsChange(
                                      'azure_responses_version',
                                      value,
                                    )
                                  }
                                  showClear
                                />
                              </div>
                            </>
                          )}

                          {supportsResponsesBootstrapRecovery(inputs.type) && (
                            <div>
                              <Form.Switch
                                field='responses_stream_bootstrap_recovery_enabled'
                                label={t('允许该渠道参与 Responses 启动恢复')}
                                checkedText={t('开')}
                                uncheckedText={t('关')}
                                onChange={(value) =>
                                  handleChannelOtherSettingsChange(
                                    'responses_stream_bootstrap_recovery_enabled',
                                    value,
                                  )
                                }
                                extraText={t(
                                  '仅在已全局开启后生效。开启后，该渠道可参与 /v1/responses 首包前的恢复等待窗口。',
                                )}
                              />
                            </div>
                          )}

                          {inputs.type === 8 && (
                            <>
                              <Banner
                                type='warning'
                                description={t(
                                  '如果你对接的是上游One API或者New API等转发项目，请使用OpenAI类型，不要使用此类型，除非你知道你在做什么。',
                                )}
                                className='!rounded-lg'
                              />
                              <div>
                                <Form.Input
                                  field='base_url'
                                  label={t('完整的 Base URL，支持变量{model}')}
                                  placeholder={t(
                                    '请输入完整的URL，例如：https://api.openai.com/v1/chat/completions',
                                  )}
                                  onChange={(value) =>
                                    handleInputChange('base_url', value)
                                  }
                                  showClear
                                  disabled={isIonetLocked}
                                />
                              </div>
                            </>
                          )}

                          {inputs.type === 37 && (
                            <Banner
                              type='warning'
                              description={t(
                                'Dify渠道只适配chatflow和agent，并且agent不支持图片！',
                              )}
                              className='!rounded-lg'
                            />
                          )}

                          {inputs.type !== 3 &&
                            inputs.type !== 8 &&
                            inputs.type !== 22 &&
                            inputs.type !== 36 &&
                            (inputs.type !== 45 || doubaoApiEditUnlocked) && (
                              <div>
                                <Form.Input
                                  field='base_url'
                                  label={t('API地址')}
                                  placeholder={t(
                                    '此项可选，用于通过自定义API地址来进行 API 调用，末尾不要带/v1和/',
                                  )}
                                  onChange={(value) =>
                                    handleInputChange('base_url', value)
                                  }
                                  showClear
                                  disabled={isIonetLocked}
                                  extraText={t(
                                    '对于官方渠道，new-api已经内置地址，除非是第三方代理站点或者Azure的特殊接入地址，否则不需要填写',
                                  )}
                                />
                              </div>
                            )}

                          {inputs.type === 22 && (
                            <div>
                              <Form.Input
                                field='base_url'
                                label={t('私有部署地址')}
                                placeholder={t(
                                  '请输入私有部署地址，格式为：https://fastgpt.run/api/openapi',
                                )}
                                onChange={(value) =>
                                  handleInputChange('base_url', value)
                                }
                                showClear
                                disabled={isIonetLocked}
                              />
                            </div>
                          )}

                          {inputs.type === 36 && (
                            <div>
                              <Form.Input
                                field='base_url'
                                label={t(
                                  '注意非Chat API，请务必填写正确的API地址，否则可能导致无法使用',
                                )}
                                placeholder={t(
                                  '请输入到 /suno 前的路径，通常就是域名，例如：https://api.example.com',
                                )}
                                onChange={(value) =>
                                  handleInputChange('base_url', value)
                                }
                                showClear
                                disabled={isIonetLocked}
                              />
                            </div>
                          )}

                          {inputs.type === 45 && !doubaoApiEditUnlocked && (
                            <div>
                              <Form.Select
                                field='base_url'
                                label={t('API地址')}
                                placeholder={t('请选择API地址')}
                                onChange={(value) =>
                                  handleInputChange('base_url', value)
                                }
                                optionList={[
                                  {
                                    value: 'https://ark.cn-beijing.volces.com',
                                    label: 'https://ark.cn-beijing.volces.com',
                                  },
                                  {
                                    value:
                                      'https://ark.ap-southeast.bytepluses.com',
                                    label:
                                      'https://ark.ap-southeast.bytepluses.com',
                                  },
                                  {
                                    value:
                                      DEPRECATED_DOUBAO_CODING_PLAN_BASE_URL,
                                    label: doubaoCodingPlanOptionLabel,
                                    disabled:
                                      !canKeepDeprecatedDoubaoCodingPlan,
                                  },
                                ]}
                                defaultValue='https://ark.cn-beijing.volces.com'
                                disabled={isIonetLocked}
                              />
                            </div>
                          )}
                        </div>
                      )}

                      {/* Model Selection - Part of Core Config */}
                      <div className='semi-form-field'>
                        <div
                          id='models-label'
                          className='semi-form-field-label semi-form-field-label-left semi-form-field-label-required'
                        >
                          <div className='semi-form-field-label-text'>
                            {t('模型')}
                          </div>
                        </div>
                        <Form.Select
                          field='models'
                          noLabel
                          aria-labelledby='models-label'
                          aria-label={t('模型')}
                          placeholder={t('请选择该渠道所支持的模型')}
                          rules={[{ required: true, message: t('请选择模型') }]}
                          multiple
                          filter={selectFilter}
                          allowCreate
                          autoClearSearchValue={false}
                          searchPosition='dropdown'
                          optionList={modelOptions}
                          onSearch={(value) => setModelSearchValue(value)}
                          innerBottomSlot={
                            modelSearchHintText ? (
                              <Text className='px-3 py-2 block text-xs !text-semi-color-text-2'>
                                {modelSearchHintText}
                              </Text>
                            ) : null
                          }
                          style={{ width: '100%' }}
                          onChange={(value) =>
                            handleInputChange('models', value)
                          }
                          renderSelectedItem={(optionNode) => {
                            const modelName = String(optionNode?.value ?? '');
                            return {
                              isRenderInTag: true,
                              content: (
                                <span
                                  className='cursor-pointer select-none'
                                  role='button'
                                  tabIndex={0}
                                  title={t('点击复制模型名称')}
                                  onClick={async (e) => {
                                    e.stopPropagation();
                                    const ok = await copy(modelName);
                                    if (ok) {
                                      showSuccess(
                                        t('已复制：{{name}}', {
                                          name: modelName,
                                        }),
                                      );
                                    } else {
                                      showError(t('复制失败'));
                                    }
                                  }}
                                >
                                  {optionNode.label || modelName}
                                </span>
                              ),
                            };
                          }}
                          extraText={
                            <Space>
                              <Button
                                size='small'
                                type='primary'
                                onClick={() =>
                                  handleInputChange('models', basicModels)
                                }
                              >
                                {t('填入相关模型')}
                              </Button>
                              {MODEL_FETCHABLE_CHANNEL_TYPES.has(
                                inputs.type,
                              ) && (
                                <Button
                                  size='small'
                                  type='tertiary'
                                  onClick={() =>
                                    fetchUpstreamModelList('models')
                                  }
                                >
                                  {t('获取模型列表')}
                                </Button>
                              )}
                              <Dropdown
                                trigger='click'
                                position='bottomRight'
                                menu={[
                                  {
                                    node: 'item',
                                    name: t('填入所有模型'),
                                    onClick: () =>
                                      handleInputChange('models', fullModels),
                                  },
                                  ...(inputs.type === 4 && isEdit
                                    ? [
                                        {
                                          node: 'item',
                                          name: t('Ollama 模型管理'),
                                          onClick: () =>
                                            setOllamaModalVisible(true),
                                        },
                                      ]
                                    : []),
                                  { node: 'divider' },
                                  {
                                    node: 'item',
                                    name: t('复制所有模型'),
                                    onClick: () => {
                                      if (inputs.models.length === 0) {
                                        showInfo(t('没有模型可以复制'));
                                        return;
                                      }
                                      try {
                                        copy(inputs.models.join(','));
                                        showSuccess(
                                          t('模型列表已复制到剪贴板'),
                                        );
                                      } catch (error) {
                                        showError(t('复制失败'));
                                      }
                                    },
                                  },
                                  {
                                    node: 'item',
                                    name: t('清除所有模型'),
                                    type: 'danger',
                                    onClick: () =>
                                      handleInputChange('models', []),
                                  },
                                  ...(modelGroups && modelGroups.length > 0
                                    ? [
                                        { node: 'divider' },
                                        ...modelGroups.map((group) => ({
                                          node: 'item',
                                          name: group.name,
                                          onClick: () => {
                                            let items = [];
                                            try {
                                              if (Array.isArray(group.items)) {
                                                items = group.items;
                                              } else if (
                                                typeof group.items === 'string'
                                              ) {
                                                const parsed = JSON.parse(
                                                  group.items || '[]',
                                                );
                                                if (Array.isArray(parsed))
                                                  items = parsed;
                                              }
                                            } catch {}
                                            const current =
                                              formApiRef.current?.getValue(
                                                'models',
                                              ) ||
                                              inputs.models ||
                                              [];
                                            const merged = Array.from(
                                              new Set(
                                                [...current, ...items]
                                                  .map((m) => (m || '').trim())
                                                  .filter(Boolean),
                                              ),
                                            );
                                            handleInputChange('models', merged);
                                          },
                                        })),
                                      ]
                                    : []),
                                ]}
                              >
                                <Button size='small' type='tertiary'>
                                  {t('更多')} <IconChevronDown size={12} />
                                </Button>
                              </Dropdown>
                            </Space>
                          }
                        />
                      </div>

                      {/* Custom Model Name - Core Config */}
                      <Form.Input
                        field='custom_model'
                        label={t('自定义模型名称')}
                        placeholder={t('输入自定义模型名称')}
                        onChange={(value) => setCustomModel(value.trim())}
                        value={customModel}
                        suffix={
                          <Button
                            size='small'
                            type='primary'
                            onClick={addCustomModels}
                          >
                            {t('填入')}
                          </Button>
                        }
                      />

                      {/* Groups - Core Config */}
                      <div className='semi-form-field'>
                        <div
                          id='groups-label'
                          className='semi-form-field-label semi-form-field-label-left'
                        >
                          <div className='semi-form-field-label-text'>
                            {t('分组')}
                          </div>
                        </div>
                        <Form.Select
                          field='groups'
                          noLabel
                          aria-labelledby='groups-label'
                          aria-label={t('分组')}
                          placeholder={t('请选择可以使用该渠道的分组')}
                          multiple
                          allowAdditions
                          additionLabel={t(
                            '请在系统设置页面编辑分组倍率以添加新的分组：',
                          )}
                          optionList={groupOptions}
                          style={{ width: '100%' }}
                          position='top'
                          onChange={(value) =>
                            handleInputChange('groups', value)
                          }
                        />
                      </div>

                      {/* Model Mapping - Core Config */}
                      <div
                        data-channel-edit-focus-target={
                          CHANNEL_EDIT_FOCUS_TARGETS.MODEL_MAPPING
                        }
                      >
                        <JSONEditor
                          key={`model_mapping-${isEdit ? channelId : 'new'}`}
                          field='model_mapping'
                          label={t('模型重定向')}
                          placeholder={
                            t(
                              '此项可选，用于修改请求体中的模型名称，为一个 JSON 字符串，键为请求中模型名称，值为要替换的模型名称，例如：',
                            ) +
                            `\n${JSON.stringify(MODEL_MAPPING_EXAMPLE, null, 2)}`
                          }
                          value={inputs.model_mapping || ''}
                          onChange={(value) =>
                            handleInputChange('model_mapping', value)
                          }
                          template={MODEL_MAPPING_EXAMPLE}
                          templateLabel={t('填入模板')}
                          editorType='keyValue'
                          formApi={formApiRef.current}
                          renderStringValueSuffix={({ pairKey, value }) => {
                            if (
                              !MODEL_FETCHABLE_CHANNEL_TYPES.has(inputs.type)
                            ) {
                              return null;
                            }
                            const disabled = !String(pairKey ?? '').trim();
                            return (
                              <Tooltip content={t('选择模型')}>
                                <Button
                                  type='tertiary'
                                  theme='borderless'
                                  size='small'
                                  icon={<IconSearch size={14} />}
                                  disabled={disabled}
                                  onClick={(e) => {
                                    e.stopPropagation();
                                    openModelMappingValueModal({
                                      pairKey,
                                      value,
                                    });
                                  }}
                                />
                              </Tooltip>
                            );
                          }}
                          extraText={t(
                            '键为请求中的模型名称，值为要替换的模型名称',
                          )}
                        />
                      </div>

                      {/* Auto Ban - Core Config */}
                      <Form.Switch
                        field='auto_ban'
                        label={t('是否自动禁用')}
                        checkedText={t('开')}
                        uncheckedText={t('关')}
                        onChange={(value) => setAutoBan(value)}
                        extraText={t(
                          '仅当自动禁用开启时有效，关闭后不会自动禁用该渠道',
                        )}
                        initValue={autoBan}
                      />

                      {/* Test Model - Core Config */}
                      <Form.Input
                        field='test_model'
                        label={t('默认测试模型')}
                        placeholder={t('不填则为模型列表第一个')}
                        onChange={(value) =>
                          handleInputChange('test_model', value)
                        }
                        showClear
                      />
                    </Card>

                    {/* Advanced Settings Toggle / Collapse */}
                    {useInlineAdvancedSettings ? (
                      <Collapse
                        activeKey={advancedSettingsOpen ? ['advanced'] : []}
                        onChange={(keys) =>
                          toggleAdvancedSettings(keys.includes('advanced'))
                        }
                      >
                        <Collapse.Panel
                          header={
                            <div className='flex items-center gap-2'>
                              <IconSetting size={16} />
                              <Text className='font-medium'>
                                {t('高级设置')}
                              </Text>
                            </div>
                          }
                          itemKey='advanced'
                        >
                          {advancedSettingsContent}
                        </Collapse.Panel>
                      </Collapse>
                    ) : (
                      /* Desktop: toggle button to open side panel */
                      <div
                        className='flex items-center justify-between p-3 rounded-xl cursor-pointer transition-colors hover:bg-gray-50'
                        style={{
                          backgroundColor: advancedSettingsOpen
                            ? 'var(--semi-color-primary-light-default)'
                            : 'var(--semi-color-fill-0)',
                          border: '1px solid var(--semi-color-fill-2)',
                        }}
                        onClick={() =>
                          toggleAdvancedSettings(!advancedSettingsOpen)
                        }
                      >
                        <div className='flex items-center gap-2'>
                          <IconSetting size={16} />
                          <Text className='font-medium'>{t('高级设置')}</Text>
                        </div>
                        <div
                          className='flex items-center gap-1 text-sm'
                          style={{ color: 'var(--semi-color-primary)' }}
                        >
                          <Text
                            size='small'
                            style={{ color: 'var(--semi-color-primary)' }}
                          >
                            {advancedSettingsToggleLabel}
                          </Text>
                          <IconChevronDown
                            size={14}
                            style={{
                              transform: advancedSettingsIconTransform,
                              transition: 'transform 0.2s',
                            }}
                          />
                        </div>
                      </div>
                    )}
                  </div>
                </Spin>

                {/* Desktop: Advanced Settings Side Panel - rendered inside Form tree */}
                {!useInlineAdvancedSettings && advancedSettingsOpen && (
                  <div
                    className='fixed top-0 h-full overflow-y-auto z-[999] semi-sidesheet-inner'
                    style={{
                      width: DESKTOP_ADVANCED_SETTINGS_PANEL_WIDTH,
                      [isEdit ? 'right' : 'left']: DESKTOP_CHANNEL_SHEET_WIDTH,
                      backgroundColor: 'var(--semi-color-bg-0)',
                      borderLeft: isEdit
                        ? 'none'
                        : '1px solid var(--semi-color-border)',
                      borderRight: isEdit
                        ? '1px solid var(--semi-color-border)'
                        : 'none',
                      animation: `slideIn${isEdit ? 'Right' : 'Left'} 0.3s ease-out`,
                    }}
                  >
                    <div className='semi-sidesheet-header'>
                      <div className='semi-sidesheet-title'>
                        <Space>
                          <Tag color='cyan' shape='circle'>
                            {t('高级')}
                          </Tag>
                          <Title heading={4} className='m-0'>
                            {t('高级设置')}
                          </Title>
                        </Space>
                      </div>
                      <Button
                        className='semi-sidesheet-close'
                        type='tertiary'
                        theme='borderless'
                        icon={<IconClose />}
                        size='small'
                        onClick={() => setAdvancedSettingsOpen(false)}
                      />
                    </div>
                    <div className='semi-sidesheet-body' style={{ padding: 0 }}>
                      <div className='p-3 space-y-3'>
                        <Card className='!rounded-2xl shadow-sm border-0'>
                          <div className='mb-4 rounded-xl border border-[var(--semi-color-border)] bg-[var(--semi-color-fill-0)] px-4 py-3'>
                            <div className='flex items-center'>
                              <Avatar
                                size='small'
                                color='orange'
                                className='mr-2 shadow-md'
                              >
                                <IconSetting size={16} />
                              </Avatar>
                              <div>
                                <Text className='text-lg font-medium'>
                                  {t('高级设置')}
                                </Text>
                                <div className='text-xs text-gray-600'>
                                  {t('渠道的高级配置选项')}
                                </div>
                              </div>
                            </div>
                          </div>
                          {advancedSettingsContent}
                        </Card>
                      </div>
                    </div>
                  </div>
                )}
              </>
            );
          }}
        </Form>

        <ImagePreview
          src={modalImageUrl}
          visible={isModalOpenurl}
          onVisibleChange={(visible) => setIsModalOpenurl(visible)}
        />
      </SideSheet>
      {statusCodeRiskConfirmVisible ? (
        <Suspense fallback={null}>
          <StatusCodeRiskGuardModal
            visible={statusCodeRiskConfirmVisible}
            detailItems={statusCodeRiskDetailItems}
            onCancel={() => resolveStatusCodeRiskConfirm(false)}
            onConfirm={() => resolveStatusCodeRiskConfirm(true)}
          />
        </Suspense>
      ) : null}
      {/* 使用通用安全验证模态框 */}
      {isModalVisible ? (
        <Suspense fallback={null}>
          <SecureVerificationModal
            visible={isModalVisible}
            verificationMethods={verificationMethods}
            verificationState={verificationState}
            onVerify={executeVerification}
            onCancel={cancelVerification}
            onCodeChange={setVerificationCode}
            onMethodSwitch={switchVerificationMethod}
            title={verificationState.title}
            description={verificationState.description}
          />
        </Suspense>
      ) : null}

      {/* 使用ChannelKeyDisplay组件显示密钥 */}
      <Modal
        title={
          <div className='flex items-center'>
            <div className='w-8 h-8 rounded-full bg-green-100 dark:bg-green-900 flex items-center justify-center mr-3'>
              <svg
                className='w-4 h-4 text-green-600 dark:text-green-400'
                fill='currentColor'
                viewBox='0 0 20 20'
              >
                <path
                  fillRule='evenodd'
                  d='M5 9V7a5 5 0 0110 0v2a2 2 0 012 2v5a2 2 0 01-2 2H5a2 2 0 01-2-2v-5a2 2 0 012-2zm8-2v2H7V7a3 3 0 016 0z'
                  clipRule='evenodd'
                />
              </svg>
            </div>
            {t('渠道密钥信息')}
          </div>
        }
        visible={keyDisplayState.showModal}
        onCancel={resetKeyDisplayState}
        footer={
          <Button type='primary' onClick={resetKeyDisplayState}>
            {t('完成')}
          </Button>
        }
        width={700}
        style={{ maxWidth: '90vw' }}
      >
        <ChannelKeyDisplay
          keyData={keyDisplayState.keyData}
          showSuccessIcon={true}
          successText={t('密钥获取成功')}
          showWarning={true}
          warningText={t(
            '请妥善保管密钥信息，不要泄露给他人。如有安全疑虑，请及时更换密钥。',
          )}
        />
      </Modal>

      {paramOverrideEditorVisible ? (
        <Suspense fallback={null}>
          <ParamOverrideEditorModal
            visible={paramOverrideEditorVisible}
            value={inputs.param_override || ''}
            onCancel={() => setParamOverrideEditorVisible(false)}
            onSave={(nextValue) => {
              handleInputChange('param_override', nextValue);
              setParamOverrideEditorVisible(false);
            }}
          />
        </Suspense>
      ) : null}

      {headerProfileEditorVisible ? (
        <Suspense fallback={null}>
          <HeaderProfileEditorModal
            visible={headerProfileEditorVisible}
            saving={headerProfileEditorSaving}
            profile={headerProfileEditorProfile}
            profiles={allHeaderProfiles}
            onCancel={closeHeaderProfileEditor}
            onSave={handleSaveHeaderProfile}
          />
        </Suspense>
      ) : null}

      {modelModalVisible ? (
        <Suspense fallback={null}>
          <ModelSelectModal
            visible={modelModalVisible}
            models={fetchedModels}
            selected={inputs.models}
            redirectModels={redirectModelList}
            onConfirm={(selectedModels) => {
              handleInputChange('models', selectedModels);
              showSuccess(t('模型列表已更新'));
              setModelModalVisible(false);
            }}
            onCancel={() => setModelModalVisible(false)}
          />
        </Suspense>
      ) : null}

      {modelMappingValueModalVisible ? (
        <Suspense fallback={null}>
          <SingleModelSelectModal
            visible={modelMappingValueModalVisible}
            models={modelMappingValueModalModels}
            selected={modelMappingValueSelected}
            onConfirm={(selectedModel) => {
              const modelName = String(selectedModel ?? '').trim();
              if (!modelName) {
                showError(t('请先选择模型！'));
                return;
              }

              const mappingKey = String(modelMappingValueKey ?? '').trim();
              if (!mappingKey) {
                setModelMappingValueModalVisible(false);
                return;
              }

              let parsed = {};
              const currentMapping = inputs.model_mapping;
              if (typeof currentMapping === 'string' && currentMapping.trim()) {
                try {
                  parsed = JSON.parse(currentMapping);
                } catch (error) {
                  parsed = {};
                }
              } else if (
                currentMapping &&
                typeof currentMapping === 'object' &&
                !Array.isArray(currentMapping)
              ) {
                parsed = currentMapping;
              }
              if (
                !parsed ||
                typeof parsed !== 'object' ||
                Array.isArray(parsed)
              ) {
                parsed = {};
              }

              parsed[mappingKey] = modelName;
              const nextMapping = JSON.stringify(parsed, null, 2);
              handleInputChange('model_mapping', nextMapping);
              if (formApiRef.current) {
                formApiRef.current.setValue('model_mapping', nextMapping);
              }
              setModelMappingValueModalVisible(false);
            }}
            onCancel={() => setModelMappingValueModalVisible(false)}
          />
        </Suspense>
      ) : null}

      {ollamaModalVisible ? (
        <Suspense fallback={null}>
          <OllamaModelModal
            visible={ollamaModalVisible}
            onCancel={() => setOllamaModalVisible(false)}
            channelId={channelId}
            channelInfo={inputs}
            onModelsUpdate={(options = {}) => {
              // 当模型更新后，重新获取模型列表以更新表单
              fetchUpstreamModelList('models', { silent: !!options.silent });
            }}
            onApplyModels={({ mode, modelIds } = {}) => {
              if (!Array.isArray(modelIds) || modelIds.length === 0) {
                return;
              }
              const existingModels = Array.isArray(inputs.models)
                ? inputs.models.map(String)
                : [];
              const incoming = modelIds.map(String);
              const nextModels = Array.from(
                new Set([...existingModels, ...incoming]),
              );

              handleInputChange('models', nextModels);
              if (formApiRef.current) {
                formApiRef.current.setValue('models', nextModels);
              }
              showSuccess(t('模型列表已追加更新'));
            }}
          />
        </Suspense>
      ) : null}

      <ChannelEditFocusController
        visible={props.visible}
        editFocusTarget={props.editFocusTarget}
        onOpenAdvanced={() => toggleAdvancedSettings(true)}
        onOpenRequestPolicy={(focusAdvanced) =>
          openRequestPolicyModal(focusAdvanced)
        }
        t={t}
      />
    </>
  );
};

const EDIT_FOCUS_SECTION_SELECTOR =
  '[data-channel-edit-focus-target], .semi-form-field, .semi-collapse-item, .semi-card, .semi-modal-body, .semi-sidesheet-body';
const EDIT_FOCUS_HIGHLIGHT_CLASS = 'channel-edit-focus-highlight';
const EDIT_FOCUS_OVERLAY_CLASS = 'channel-edit-focus-overlay';
const EDIT_FOCUS_OVERLAY_INSIDE_LABEL_CLASS =
  'channel-edit-focus-overlay-label-inside';
const EDIT_FOCUS_VISIBLE_MS = 2000;

const clearEditFocusOverlay = () => {
  if (typeof window === 'undefined') {
    return;
  }
  if (typeof window.__channelEditFocusOverlayCleanup === 'function') {
    window.__channelEditFocusOverlayCleanup();
  }
};

const clearEditFocusFeedback = () => {
  if (typeof window === 'undefined') {
    return;
  }
  clearEditFocusOverlay();
  document
    .querySelectorAll(`.${EDIT_FOCUS_HIGHLIGHT_CLASS}`)
    .forEach((element) => {
      if (element.channelEditFocusTimer) {
        window.clearTimeout(element.channelEditFocusTimer);
        element.channelEditFocusTimer = null;
      }
      element.classList.remove(EDIT_FOCUS_HIGHLIGHT_CLASS);
      delete element.dataset.channelEditFocusHint;
    });
};

const isVisibleEditFocusElement = (element) => {
  const rect = element.getBoundingClientRect();
  const style = window.getComputedStyle(element);
  return (
    rect.width > 0 &&
    rect.height > 0 &&
    style.display !== 'none' &&
    style.visibility !== 'hidden'
  );
};

const findEditFocusTarget = (targetName) =>
  Array.from(document.querySelectorAll('[data-channel-edit-focus-target]'))
    .reverse()
    .find(
      (item) =>
        item.dataset.channelEditFocusTarget === targetName &&
        isVisibleEditFocusElement(item),
    );

const findEditFocusSection = (text, targetName) =>
  findEditFocusTarget(targetName) ||
  Array.from(document.querySelectorAll(EDIT_FOCUS_SECTION_SELECTOR))
    .reverse()
    .find(
      (item) =>
        isVisibleEditFocusElement(item) && item.textContent?.includes(text),
    );

const scrollEditFocusElementIntoView = (element) => {
  try {
    element.scrollIntoView({ block: 'center', behavior: 'smooth' });
  } catch (error) {
    element.scrollIntoView();
  }
};

const showEditFocusOverlay = (element, hint) => {
  clearEditFocusOverlay();

  const overlay = document.createElement('div');
  overlay.className = EDIT_FOCUS_OVERLAY_CLASS;
  overlay.dataset.channelEditFocusHint = hint || '';
  document.body.appendChild(overlay);

  const syncOverlay = () => {
    if (
      !document.body.contains(element) ||
      !isVisibleEditFocusElement(element)
    ) {
      clearEditFocusOverlay();
      return;
    }

    const rect = element.getBoundingClientRect();
    const viewportWidth =
      window.innerWidth || document.documentElement.clientWidth;
    const viewportHeight =
      window.innerHeight || document.documentElement.clientHeight;
    const viewportGap = 12;
    const overlayGap = 8;
    const maxWidth = Math.max(120, viewportWidth - viewportGap * 2);
    const maxHeight = Math.max(80, viewportHeight - viewportGap * 2);
    const width = Math.min(rect.width + overlayGap * 2, maxWidth);
    const height = Math.min(rect.height + overlayGap * 2, maxHeight);
    const left = Math.min(
      Math.max(rect.left - overlayGap, viewportGap),
      viewportWidth - width - viewportGap,
    );
    const top = Math.min(
      Math.max(rect.top - overlayGap, viewportGap),
      viewportHeight - height - viewportGap,
    );

    overlay.style.left = `${left}px`;
    overlay.style.top = `${top}px`;
    overlay.style.width = `${width}px`;
    overlay.style.height = `${height}px`;
    overlay.classList.toggle(EDIT_FOCUS_OVERLAY_INSIDE_LABEL_CLASS, top <= 36);
  };

  syncOverlay();
  window.addEventListener('scroll', syncOverlay, true);
  window.addEventListener('resize', syncOverlay);

  let cleanup = null;
  const timer = window.setTimeout(() => {
    cleanup?.();
  }, EDIT_FOCUS_VISIBLE_MS);
  cleanup = () => {
    window.removeEventListener('scroll', syncOverlay, true);
    window.removeEventListener('resize', syncOverlay);
    window.clearTimeout(timer);
    overlay.remove();
    if (window.__channelEditFocusOverlayCleanup === cleanup) {
      window.__channelEditFocusOverlayCleanup = null;
    }
  };
  window.__channelEditFocusOverlayCleanup = cleanup;
};

const focusEditSection = ({ text, targetName, hint }) => {
  const element = findEditFocusSection(text, targetName);
  if (!element) {
    return;
  }
  scrollEditFocusElementIntoView(element);
  element.dataset.channelEditFocusHint = hint || text || '';
  element.classList.remove(EDIT_FOCUS_HIGHLIGHT_CLASS);
  void element.offsetWidth;
  element.classList.add(EDIT_FOCUS_HIGHLIGHT_CLASS);
  showEditFocusOverlay(element, hint || text || '');
  if (element.channelEditFocusTimer) {
    window.clearTimeout(element.channelEditFocusTimer);
  }
  element.channelEditFocusTimer = window.setTimeout(() => {
    element.classList.remove(EDIT_FOCUS_HIGHLIGHT_CLASS);
    delete element.dataset.channelEditFocusHint;
    element.channelEditFocusTimer = null;
  }, EDIT_FOCUS_VISIBLE_MS);
  if (typeof element.animate === 'function') {
    element.animate(
      [
        { transform: 'scale(1)' },
        { transform: 'scale(1.018)' },
        { transform: 'scale(1)' },
      ],
      { duration: 820, easing: 'ease-out' },
    );
  }
};

const waitForEditFocusSection = ({
  text,
  targetName,
  onReady,
  schedule,
  attempts = 12,
}) => {
  if (findEditFocusSection(text, targetName)) {
    onReady();
    return;
  }
  if (attempts <= 0) {
    return;
  }
  schedule(
    () =>
      waitForEditFocusSection({
        text,
        targetName,
        onReady,
        schedule,
        attempts: attempts - 1,
      }),
    120,
  );
};

const ChannelEditFocusController = ({
  visible,
  editFocusTarget,
  onOpenAdvanced,
  onOpenRequestPolicy,
  t,
}) => {
  const handledNonceRef = useRef(null);
  const actionsRef = useRef({ onOpenAdvanced, onOpenRequestPolicy });

  useEffect(() => {
    actionsRef.current = { onOpenAdvanced, onOpenRequestPolicy };
  }, [onOpenAdvanced, onOpenRequestPolicy]);

  useEffect(() => {
    const target = editFocusTarget?.target;
    const nonce = editFocusTarget?.nonce;
    if (!visible || typeof target !== 'number' || !nonce) {
      return undefined;
    }
    if (
      target === MODEL_TEST_EDIT_TARGETS.CORE ||
      handledNonceRef.current === nonce
    ) {
      return undefined;
    }
    handledNonceRef.current = nonce;

    const timers = [];
    const schedule = (callback, delay) => {
      const timer = window.setTimeout(callback, delay);
      timers.push(timer);
      return timer;
    };
    const openRequestPolicyWhenReady = (focusAdvanced, focusOptions) => {
      actionsRef.current.onOpenAdvanced();
      waitForEditFocusSection({
        text: t('上游请求策略'),
        onReady: () => {
          actionsRef.current.onOpenRequestPolicy(focusAdvanced);
          schedule(() => focusEditSection(focusOptions), 220);
        },
        schedule,
      });
    };
    if (target === MODEL_TEST_EDIT_TARGETS.HEADER_CONFIG) {
      openRequestPolicyWhenReady(false, {
        targetName: CHANNEL_EDIT_FOCUS_TARGETS.HEADER_CONFIG,
        text: t('客户端模板'),
        hint: t('请求头配置在这里'),
      });
    } else if (target === MODEL_TEST_EDIT_TARGETS.PARAM_OVERRIDE) {
      openRequestPolicyWhenReady(true, {
        targetName: CHANNEL_EDIT_FOCUS_TARGETS.PARAM_OVERRIDE,
        text: t('高级请求规则'),
        hint: t('参数覆盖在这里'),
      });
    } else if (target === MODEL_TEST_EDIT_TARGETS.PROXY) {
      actionsRef.current.onOpenAdvanced();
      schedule(
        () =>
          focusEditSection({
            targetName: CHANNEL_EDIT_FOCUS_TARGETS.PROXY,
            text: t('代理地址'),
            hint: t('代理地址在这里'),
          }),
        260,
      );
    } else if (target === MODEL_TEST_EDIT_TARGETS.MODEL_MAPPING) {
      schedule(
        () =>
          focusEditSection({
            targetName: CHANNEL_EDIT_FOCUS_TARGETS.MODEL_MAPPING,
            text: t('模型重定向'),
            hint: t('模型重定向在这里'),
          }),
        120,
      );
    }

    return () => {
      timers.forEach((timer) => window.clearTimeout(timer));
    };
  }, [visible, editFocusTarget, t]);

  return null;
};

export default EditChannelModal;
