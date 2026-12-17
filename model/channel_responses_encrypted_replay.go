package model

import (
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// MarkResponsesEncryptedReplayObservation records one piece of encrypted
// reasoning replay evidence for a channel.
//
// rejected 证据逐次累加，达到阈值后解析器才会把渠道判为不支持回放；达到阈值后
// 不再写库（preflight 已不会再把该渠道送入 opaque 请求）。accepted 证据仅作诊断
// 展示，按小时级刷新，且不能推翻新鲜或已达阈值的拒绝结论——忽略加密内容的上游
// 同样会"成功"，成功不证明它真的解密了回放状态。
func MarkResponsesEncryptedReplayObservation(channelId int, observation dto.ResponsesEncryptedReplayObservation) (dto.ChannelOtherSettings, error) {
	if channelId <= 0 || observation.ObservedAt <= 0 {
		return dto.ChannelOtherSettings{}, nil
	}
	observation.Status = strings.TrimSpace(observation.Status)
	if observation.Status != dto.ResponsesEncryptedReplayObservationStatusAccepted &&
		observation.Status != dto.ResponsesEncryptedReplayObservationStatusRejected {
		return dto.ChannelOtherSettings{}, nil
	}
	if strings.TrimSpace(observation.Source) == "" {
		observation.Source = dto.ResponsesEncryptedReplayObservationSourceObservedCall
	}
	now := time.Unix(observation.ObservedAt, 0).UTC()

	if settings, ok, err := cachedResponsesEncryptedReplayObservationSettings(channelId, observation, now); err != nil {
		return dto.ChannelOtherSettings{}, err
	} else if ok {
		return settings, nil
	}

	var updatedSettings dto.ChannelOtherSettings
	updatedOtherSettings := ""
	shouldReloadCache := false
	err := DB.Transaction(func(tx *gorm.DB) error {
		channel := &Channel{}
		query := tx
		if !common.UsingSQLite {
			query = query.Clauses(clause.Locking{Strength: "UPDATE"})
		}
		if err := query.First(channel, channelId).Error; err != nil {
			return err
		}
		settings := dto.ChannelOtherSettings{}
		if channel.OtherSettings != "" {
			if err := common.UnmarshalJsonStr(channel.OtherSettings, &settings); err != nil {
				return err
			}
		}
		if settings.ResponsesCapabilityRegistry == nil {
			settings.ResponsesCapabilityRegistry = &dto.ResponsesChannelCapabilityRegistry{}
		}
		merged, changed := mergeResponsesEncryptedReplayObservation(settings.ResponsesCapabilityRegistry.EncryptedReplay, observation, now)
		if !changed {
			updatedSettings = settings
			return nil
		}
		settings.ResponsesCapabilityRegistry.EncryptedReplay = &merged
		settings.ResponsesCapabilityRegistry.Source = "observed_calls"
		channel.SetOtherSettings(settings)
		if err := tx.Model(&Channel{}).Where("id = ?", channelId).Update("settings", channel.OtherSettings).Error; err != nil {
			return err
		}
		updatedSettings = settings
		updatedOtherSettings = channel.OtherSettings
		shouldReloadCache = true
		return nil
	})
	if err != nil {
		return dto.ChannelOtherSettings{}, err
	}
	if shouldReloadCache {
		CacheUpdateChannelOtherSettings(channelId, updatedOtherSettings)
	}
	return updatedSettings, nil
}

// ClearResponsesEncryptedReplayObservation removes the observed evidence so the
// channel falls back to manual overrides and profile defaults. Used by the
// admin capability endpoint as the recovery path for a misattributed rejection.
func ClearResponsesEncryptedReplayObservation(channelId int) (dto.ChannelOtherSettings, error) {
	if channelId <= 0 {
		return dto.ChannelOtherSettings{}, nil
	}
	var updatedSettings dto.ChannelOtherSettings
	updatedOtherSettings := ""
	shouldReloadCache := false
	err := DB.Transaction(func(tx *gorm.DB) error {
		channel := &Channel{}
		query := tx
		if !common.UsingSQLite {
			query = query.Clauses(clause.Locking{Strength: "UPDATE"})
		}
		if err := query.First(channel, channelId).Error; err != nil {
			return err
		}
		settings := dto.ChannelOtherSettings{}
		if channel.OtherSettings != "" {
			if err := common.UnmarshalJsonStr(channel.OtherSettings, &settings); err != nil {
				return err
			}
		}
		if settings.ResponsesCapabilityRegistry == nil || settings.ResponsesCapabilityRegistry.EncryptedReplay == nil {
			updatedSettings = settings
			return nil
		}
		settings.ResponsesCapabilityRegistry.EncryptedReplay = nil
		channel.SetOtherSettings(settings)
		if err := tx.Model(&Channel{}).Where("id = ?", channelId).Update("settings", channel.OtherSettings).Error; err != nil {
			return err
		}
		updatedSettings = settings
		updatedOtherSettings = channel.OtherSettings
		shouldReloadCache = true
		return nil
	})
	if err != nil {
		return dto.ChannelOtherSettings{}, err
	}
	if shouldReloadCache {
		CacheUpdateChannelOtherSettings(channelId, updatedOtherSettings)
	}
	return updatedSettings, nil
}

func cachedResponsesEncryptedReplayObservationSettings(channelId int, observation dto.ResponsesEncryptedReplayObservation, now time.Time) (dto.ChannelOtherSettings, bool, error) {
	if !common.MemoryCacheEnabled {
		return dto.ChannelOtherSettings{}, false, nil
	}
	channel, err := CacheGetChannel(channelId)
	if err != nil || channel == nil || channel.OtherSettings == "" {
		return dto.ChannelOtherSettings{}, false, nil
	}
	settings := dto.ChannelOtherSettings{}
	if err := common.UnmarshalJsonStr(channel.OtherSettings, &settings); err != nil {
		return dto.ChannelOtherSettings{}, false, err
	}
	if settings.ResponsesCapabilityRegistry == nil {
		return dto.ChannelOtherSettings{}, false, nil
	}
	if _, changed := mergeResponsesEncryptedReplayObservation(settings.ResponsesCapabilityRegistry.EncryptedReplay, observation, now); changed {
		return dto.ChannelOtherSettings{}, false, nil
	}
	return settings, true, nil
}

// mergeResponsesEncryptedReplayObservation folds one observation into the
// existing record and reports whether the record changed. It is pure so the
// cache fast path and the transactional path share identical semantics.
func mergeResponsesEncryptedReplayObservation(existing *dto.ResponsesEncryptedReplayObservation, next dto.ResponsesEncryptedReplayObservation, now time.Time) (dto.ResponsesEncryptedReplayObservation, bool) {
	merged := next
	if next.Status == dto.ResponsesEncryptedReplayObservationStatusAccepted {
		merged.ExpiresAt = next.ObservedAt + dto.ResponsesEncryptedReplayRejectedTTLSeconds
		if existing != nil {
			if existing.IsFresh(now) {
				if existing.Status == dto.ResponsesEncryptedReplayObservationStatusRejected {
					// 拒绝证据尚在有效期内（含未达阈值的待累积证据）时，成功证据不能清掉它。
					return *existing, false
				}
				if existing.Status == dto.ResponsesEncryptedReplayObservationStatusAccepted &&
					next.ObservedAt-existing.ObservedAt < dto.ResponsesEncryptedReplayAcceptedRefreshSeconds {
					return *existing, false
				}
			}
			if existing.Status == dto.ResponsesEncryptedReplayObservationStatusAccepted && existing.EvidenceCount > 0 {
				merged.EvidenceCount = existing.EvidenceCount + 1
			} else {
				merged.EvidenceCount = 1
			}
		} else {
			merged.EvidenceCount = 1
		}
		return merged, true
	}

	merged.Status = dto.ResponsesEncryptedReplayObservationStatusRejected
	merged.ExpiresAt = next.ObservedAt + dto.ResponsesEncryptedReplayRejectedTTLSeconds
	if existing != nil && existing.Status == dto.ResponsesEncryptedReplayObservationStatusRejected && existing.IsFresh(now) {
		if existing.Rejects() {
			// 已达证据阈值：该渠道不会再收到 opaque 请求，不再写库。
			return *existing, false
		}
		// Only a new caller adds evidence. Repeating rejections from callers
		// already on record must not bump the count, extend the expiry or
		// rewrite the row; the count tracks evidence-bearing distinct callers.
		scratch := &dto.ResponsesEncryptedReplayObservation{}
		for _, userID := range existing.EvidenceUsers {
			scratch.MergeEvidenceUser(userID)
		}
		baselineUsers := len(scratch.EvidenceUsers)
		for _, userID := range next.EvidenceUsers {
			scratch.MergeEvidenceUser(userID)
		}
		if len(scratch.EvidenceUsers) == baselineUsers {
			return *existing, false
		}
		merged.EvidenceUsers = scratch.EvidenceUsers
		merged.EvidenceCount = existing.EvidenceCount + 1
		if merged.EvidenceCount > dto.ResponsesEncryptedReplayRejectedEvidenceThreshold {
			merged.EvidenceCount = dto.ResponsesEncryptedReplayRejectedEvidenceThreshold
		}
		return merged, true
	}
	merged.EvidenceCount = 1
	// Normalize the incoming caller list (dedupe, positive ids, bounded) even
	// on the first record so hand-crafted payloads cannot stuff the list.
	scratch := &dto.ResponsesEncryptedReplayObservation{}
	for _, userID := range merged.EvidenceUsers {
		scratch.MergeEvidenceUser(userID)
	}
	merged.EvidenceUsers = scratch.EvidenceUsers
	return merged, true
}
