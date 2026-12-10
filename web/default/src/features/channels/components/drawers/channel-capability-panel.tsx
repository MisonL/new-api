import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { Button } from '@/components/ui/button'
import { StatusBadge, type StatusVariant } from '@/components/status-badge'
import {
  clearChannelEncryptedReplayObservation,
  getChannelCapability,
} from '../../api'
import type {
  ChannelCapabilityData,
  ChannelEncryptedReasoningReplayCapability,
  ResponsesEncryptedReplayObservation,
} from '../../types'

type ChannelCapabilityPanelProps = {
  channelId: number | null
  enabled: boolean
  /**
   * Called after the server clears the encrypted-replay observation so the
   * host drawer can drop the stale observation from its settings snapshot.
   * Refetching the channel detail here would reset the whole form and discard
   * unsaved edits.
   */
  onObservationCleared?: () => void
}

const capabilityVariantMap: Record<string, StatusVariant> = {
  supported: 'success',
  unsupported: 'danger',
  unknown: 'neutral',
}

function formatUnixSeconds(seconds?: number): string {
  if (!seconds || seconds <= 0) {
    return ''
  }
  return new Date(seconds * 1000).toLocaleString()
}

function capabilityLabelKey(capability: string): string {
  switch (capability) {
    case 'supported':
      return 'Supported'
    case 'unsupported':
      return 'Unsupported'
    default:
      return 'Unknown'
  }
}

function sourceLabelKey(source: string): string {
  switch (source) {
    case 'strip_setting':
      return 'Manual strip switch'
    case 'manual_setting':
      return 'Manual capability setting'
    case 'observation':
      return 'Observed call evidence'
    case 'profile':
      return 'Upstream profile'
    default:
      return 'Channel type default'
  }
}

function observationNoteKey(
  capability: ChannelEncryptedReasoningReplayCapability
): string {
  const observation = capability.observation
  if (!observation) {
    return ''
  }
  if (capability.observation_effective) {
    return ''
  }
  if (observation.status === 'rejected') {
    return 'Evidence is below the threshold or overridden by a manual setting'
  }
  return 'Accepted observations are diagnostic only and never change routing'
}

function CapabilityObservationBlock(props: {
  observation: ResponsesEncryptedReplayObservation
}) {
  const { t } = useTranslation()
  const observation = props.observation
  const expiresAt = formatUnixSeconds(observation.expires_at)
  return (
    <div className='bg-muted/40 space-y-1 rounded-md border p-2'>
      <div className='flex flex-wrap items-center gap-x-3 gap-y-1'>
        <span>
          {t('Observation')}: {observation.status || '-'}
        </span>
        <span>
          {t('Evidence')}: {observation.evidence_count ?? 0}
        </span>
        {observation.model ? (
          <span>
            {t('Model')}: {observation.model}
          </span>
        ) : null}
        {expiresAt ? (
          <span>
            {t('Expires')}: {expiresAt}
          </span>
        ) : null}
      </div>
      {observation.reason ? (
        <div className='text-muted-foreground font-mono text-[11px] break-all'>
          {observation.reason}
        </div>
      ) : null}
    </div>
  )
}

function CapabilitySkipCounts(props: { data: ChannelCapabilityData }) {
  const { t } = useTranslation()
  const rows = props.data.skip_counts_24h ?? []
  if (rows.length === 0) {
    return (
      <div className='text-muted-foreground'>
        {t('No routing skips recorded in the last 24 hours')}
      </div>
    )
  }
  return (
    <div className='space-y-0.5'>
      <div className='text-muted-foreground'>
        {t('Routing skips in the last 24 hours (this instance)')}:
      </div>
      {rows.map((row) => (
        <div key={row.reason} className='font-mono text-[11px]'>
          {row.reason} x {row.count}
        </div>
      ))}
    </div>
  )
}

export function ChannelCapabilityPanel(props: ChannelCapabilityPanelProps) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const enabled = props.enabled && Boolean(props.channelId)

  const capabilityQuery = useQuery({
    queryKey: ['channel_capability', props.channelId],
    queryFn: () => getChannelCapability(props.channelId as number),
    enabled,
  })

  const clearMutation = useMutation({
    mutationFn: () =>
      clearChannelEncryptedReplayObservation(props.channelId as number),
    onSuccess: (response) => {
      if (response.success) {
        toast.success(t('Encrypted reasoning replay observation cleared'))
        queryClient.setQueryData(
          ['channel_capability', props.channelId],
          response
        )
        props.onObservationCleared?.()
      } else {
        toast.error(response.message || t('Operation failed'))
      }
    },
    onError: () => {
      toast.error(t('Operation failed'))
    },
  })

  const data = capabilityQuery.data?.data
  if (!enabled || !capabilityQuery.data?.success || !data) {
    return null
  }

  const capability = data.encrypted_reasoning_replay
  const observationNote = observationNoteKey(capability)

  return (
    <div className='space-y-2 border-t px-4 py-3 text-xs'>
      <div className='flex items-center justify-between gap-3'>
        <span className='text-sm font-medium'>
          {t('Encrypted reasoning replay capability')}
        </span>
        <StatusBadge
          label={t(capabilityLabelKey(capability.capability))}
          variant={capabilityVariantMap[capability.capability] || 'neutral'}
          copyable={false}
        />
      </div>
      <div className='text-muted-foreground'>
        {t('Source')}: {t(sourceLabelKey(capability.source))}
        {capability.upstream_profile
          ? ` · ${t('Upstream Profile')}: ${capability.upstream_profile}`
          : ''}
      </div>
      {capability.observation ? (
        <CapabilityObservationBlock observation={capability.observation} />
      ) : null}
      {observationNote ? (
        <div className='text-muted-foreground'>{t(observationNote)}</div>
      ) : null}
      <CapabilitySkipCounts data={data} />
      {capability.observation ? (
        <div className='flex justify-end'>
          <Button
            type='button'
            size='sm'
            variant='outline'
            onClick={() => clearMutation.mutate()}
            disabled={clearMutation.isPending}
          >
            {t('Clear observation')}
          </Button>
        </div>
      ) : null}
    </div>
  )
}
