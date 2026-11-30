package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/oh-my-cpa/oh-my-cpa/internal/lending"
)

// Handwritten allowlists for the write path. The engine's domain types are not
// serialized directly: a field added to the engine must be added here before it
// can reach the wire, which is the same rule the read path follows.

type lendingApplyRequestDTO struct {
	PoolID string                `json:"pool_id"`
	Cards  []lendingApplyCardDTO `json:"cards"`
}

type lendingApplyCardDTO struct {
	AuthIndex       string `json:"auth_index"`
	Name            string `json:"name"`
	CurrentPriority *int   `json:"current_priority"`
	TargetPriority  int    `json:"target_priority"`
}

// UnmarshalJSON keeps `current_priority` required while still allowing an
// explicit null: absent is a malformed confirmation sheet, null is "not set".
// The field is a non-pointer RawMessage because a pointer cannot tell those two
// apart - encoding/json leaves a pointer nil for a JSON null.
func (c *lendingApplyCardDTO) UnmarshalJSON(data []byte) error {
	var raw struct {
		AuthIndex       *string         `json:"auth_index"`
		Name            *string         `json:"name"`
		CurrentPriority json.RawMessage `json:"current_priority"`
		TargetPriority  *int            `json:"target_priority"`
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&raw); err != nil {
		return err
	}
	if raw.AuthIndex == nil || raw.Name == nil || raw.TargetPriority == nil || len(raw.CurrentPriority) == 0 {
		return errors.New("auth_index, name, current_priority and target_priority are required")
	}
	c.AuthIndex = *raw.AuthIndex
	c.Name = *raw.Name
	c.TargetPriority = *raw.TargetPriority
	c.CurrentPriority = nil
	if !bytes.Equal(bytes.TrimSpace(raw.CurrentPriority), []byte("null")) {
		var value int
		if err := json.Unmarshal(raw.CurrentPriority, &value); err != nil {
			return fmt.Errorf("current_priority must be an integer or null: %w", err)
		}
		c.CurrentPriority = &value
	}
	return nil
}

type lendingApplyResultDTO struct {
	BatchID         string                 `json:"batch_id"`
	RevertOfBatchID string                 `json:"revert_of_batch_id,omitempty"`
	PoolID          string                 `json:"pool_id"`
	Provider        string                 `json:"provider"`
	Source          string                 `json:"source"`
	Result          string                 `json:"result"`
	ReasonCode      string                 `json:"reason_code"`
	Counts          lendingCountsDTO       `json:"counts"`
	Cards           []lendingCardResultDTO `json:"cards"`
	Revert          *lendingRevertInfoDTO  `json:"revert,omitempty"`
	Warnings        []string               `json:"warnings,omitempty"`
}

type lendingCountsDTO struct {
	Requested    int `json:"requested"`
	Applied      int `json:"applied"`
	Failed       int `json:"failed"`
	Skipped      int `json:"skipped"`
	NotAttempted int `json:"not_attempted"`
}

type lendingCardResultDTO struct {
	AuthIndex      string `json:"auth_index"`
	Name           string `json:"name"`
	DisplayName    string `json:"display_name"`
	Status         string `json:"status"`
	OldPriority    *int   `json:"old_priority"`
	TargetPriority int    `json:"target_priority"`
	NewPriority    *int   `json:"new_priority"`
	ErrorCode      string `json:"error_code"`
	Message        string `json:"message"`
}

type lendingRevertInfoDTO struct {
	Available   bool   `json:"available"`
	BatchID     string `json:"batch_id"`
	ExpiresAtMS int64  `json:"expires_at_ms"`
}

type lendingRevertPreviewDTO struct {
	BatchID         string                        `json:"batch_id"`
	Source          string                        `json:"source"`
	PoolID          string                        `json:"pool_id"`
	Provider        string                        `json:"provider"`
	ExpiresAtMS     int64                         `json:"expires_at_ms"`
	Expired         bool                          `json:"expired"`
	RestorableCount int                           `json:"restorable_count"`
	Cards           []lendingRevertPreviewCardDTO `json:"cards"`
}

type lendingRevertPreviewCardDTO struct {
	AuthIndex       string `json:"auth_index"`
	Name            string `json:"name"`
	DisplayName     string `json:"display_name"`
	Status          string `json:"status"`
	CurrentPriority *int   `json:"current_priority"`
	RestorePriority int    `json:"restore_priority"`
	Message         string `json:"message"`
}

type lendingAdjustmentsDTO struct {
	Items      []lendingAdjustmentDTO `json:"items"`
	NextCursor string                 `json:"next_cursor"`
}

type lendingAdjustmentDTO struct {
	ID            int64  `json:"id"`
	OccurredAtMS  int64  `json:"occurred_at_ms"`
	CompletedAtMS *int64 `json:"completed_at_ms"`
	Source        string `json:"source"`
	Action        string `json:"action"`
	PoolID        string `json:"pool_id"`
	Provider      string `json:"provider"`
	AuthIndex     string `json:"auth_index"`
	Name          string `json:"name"`
	DisplayName   string `json:"display_name"`
	OldPriority   *int   `json:"old_priority"`
	NewPriority   int    `json:"new_priority"`
	Reason        string `json:"reason"`
	Result        string `json:"result"`
	ErrorCode     string `json:"error_code"`
	BatchID       string `json:"batch_id"`
}

func projectLendingApplyResult(result lending.ApplyResult) lendingApplyResultDTO {
	cards := make([]lendingCardResultDTO, 0, len(result.Cards))
	for _, card := range result.Cards {
		cards = append(cards, lendingCardResultDTO{
			AuthIndex:      card.AuthIndex,
			Name:           card.Name,
			DisplayName:    card.DisplayName,
			Status:         card.Status,
			OldPriority:    card.OldPriority,
			TargetPriority: card.TargetPriority,
			NewPriority:    card.NewPriority,
			ErrorCode:      card.ErrorCode,
			Message:        card.Message,
		})
	}
	dto := lendingApplyResultDTO{
		BatchID:         result.BatchID,
		RevertOfBatchID: result.RevertOfBatchID,
		PoolID:          result.PoolID,
		Provider:        result.Provider,
		Source:          string(result.Source),
		Result:          result.Result,
		ReasonCode:      result.ReasonCode,
		Counts: lendingCountsDTO{
			Requested:    result.Counts.Requested,
			Applied:      result.Counts.Applied,
			Failed:       result.Counts.Failed,
			Skipped:      result.Counts.Skipped,
			NotAttempted: result.Counts.NotAttempted,
		},
		Cards:    cards,
		Warnings: result.Warnings,
	}
	if result.Revert != nil {
		dto.Revert = &lendingRevertInfoDTO{
			Available:   result.Revert.Available,
			BatchID:     result.Revert.BatchID,
			ExpiresAtMS: result.Revert.ExpiresAtMS,
		}
	}
	return dto
}

func projectLendingRevertPreview(preview lending.RevertPreview) lendingRevertPreviewDTO {
	cards := make([]lendingRevertPreviewCardDTO, 0, len(preview.Cards))
	for _, card := range preview.Cards {
		cards = append(cards, lendingRevertPreviewCardDTO{
			AuthIndex:       card.AuthIndex,
			Name:            card.Name,
			DisplayName:     card.DisplayName,
			Status:          card.Status,
			CurrentPriority: card.CurrentPriority,
			RestorePriority: card.RestorePriority,
			Message:         card.Message,
		})
	}
	return lendingRevertPreviewDTO{
		BatchID:         preview.BatchID,
		PoolID:          preview.PoolID,
		Source:          string(preview.Source),
		Provider:        preview.Provider,
		ExpiresAtMS:     preview.ExpiresAtMS,
		Expired:         preview.Expired,
		RestorableCount: preview.RestorableCount,
		Cards:           cards,
	}
}

func projectLendingAdjustments(page lending.AdjustmentPage) lendingAdjustmentsDTO {
	items := make([]lendingAdjustmentDTO, 0, len(page.Items))
	for _, adjustment := range page.Items {
		items = append(items, lendingAdjustmentDTO{
			ID:            adjustment.ID,
			OccurredAtMS:  adjustment.OccurredAtMS,
			CompletedAtMS: adjustment.CompletedAtMS,
			Source:        string(adjustment.Source),
			Action:        adjustment.Action,
			PoolID:        adjustment.PoolID,
			Provider:      adjustment.Provider,
			AuthIndex:     adjustment.AuthIndex,
			Name:          adjustment.Name,
			DisplayName:   adjustment.DisplayName,
			OldPriority:   adjustment.OldPriority,
			NewPriority:   adjustment.NewPriority,
			Reason:        adjustment.Reason,
			Result:        adjustment.Result,
			ErrorCode:     adjustment.ErrorCode,
			BatchID:       adjustment.BatchID,
		})
	}
	return lendingAdjustmentsDTO{Items: items, NextCursor: page.NextCursor}
}
