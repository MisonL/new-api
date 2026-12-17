package oaichat

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/QuantumNous/new-api/relaykit/dto"
	relaymedia "github.com/QuantumNous/new-api/relaykit/relayconvert/internal/media"
	sharedclaude "github.com/QuantumNous/new-api/relaykit/relayconvert/internal/shared/claude"
	kitutil "github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	"github.com/QuantumNous/new-api/relaykit/types"
)

// claudeMediaMessageFromContent maps one OpenAI media content part onto the
// Claude content block it can carry.
//
// This replaces upstream's silent default branch with the host's fail-closed
// dispatch (local patch, see LOCAL_PATCHES.md):
//   - text/* resolves to a text block instead of an image block;
//   - file blocks use their own path (file_data / file_id / file_url);
//   - a nil file source or an unsupported MIME type is an error, not a dropped
//     block;
//   - input_audio / video_url / unknown types are rejected explicitly.
//
// handled=true means the part was consumed (or intentionally dropped, which
// only happens for an empty text part). When handled=false the caller keeps
// going; no such case exists today, but the flag keeps the fallback explicit.
func claudeMediaMessageFromContent(c context.Context, mediaMessage dto.MediaContent) (*dto.ClaudeMediaMessage, bool, error) {
	switch mediaMessage.Type {
	case dto.ContentTypeText, "input_text":
		if mediaMessage.Text == "" {
			return nil, true, nil
		}
		return &dto.ClaudeMediaMessage{
			Type:         "text",
			Text:         kitutil.GetPointer[string](mediaMessage.Text),
			CacheControl: mediaMessage.CacheControl,
		}, true, nil
	case dto.ContentTypeFile:
		block, handled, err := claudeMediaMessageFromFile(c, mediaMessage)
		if err != nil {
			return nil, true, err
		}
		if handled {
			return block, true, nil
		}
		source := mediaMessage.ToFileSource()
		if source == nil {
			return nil, true, errors.New("Claude file content has no file source")
		}
		block, err = claudeMediaMessageFromSource(c, source, "formatting file for Claude")
		if err != nil {
			return nil, true, err
		}
		return block, true, nil
	case dto.ContentTypeImageURL:
		source := mediaMessage.ToFileSource()
		block, err := claudeMediaMessageFromSource(c, source, "formatting image for Claude")
		if err != nil {
			return nil, true, err
		}
		if block == nil || block.Type != "image" {
			blockType := ""
			if block != nil {
				blockType = block.Type
			}
			return nil, true, fmt.Errorf("Claude image content resolved to unsupported type %q", blockType)
		}
		return block, true, nil
	case dto.ContentTypeInputAudio, dto.ContentTypeVideoUrl:
		return nil, true, fmt.Errorf("Claude content type %q is not supported", mediaMessage.Type)
	default:
		return nil, true, fmt.Errorf("Claude content type %q is not supported", mediaMessage.Type)
	}
}

// claudeMediaMessageFromFile resolves the file-specific content part. handled
// is false when the part carries only file_id/file_url and must go through the
// generic file-source path instead.
func claudeMediaMessageFromFile(c context.Context, mediaMessage dto.MediaContent) (*dto.ClaudeMediaMessage, bool, error) {
	file := mediaMessage.GetFile()
	if file == nil {
		return nil, true, errors.New("Claude file content is missing file metadata")
	}
	if file.FileData == "" {
		if file.FileId == "" && file.FileUrl == "" {
			return nil, true, errors.New("Claude file content requires file_data, file_id, or file_url")
		}
		return nil, false, nil
	}

	mimeType, err := resolveClaudeFileMimeType(file)
	if err != nil {
		return nil, true, err
	}
	source := types.NewFileSourceFromData(file.FileData, mimeType)
	base64Data, resolvedMimeType, err := relaymedia.ResolveBase64Data(c, source, "formatting file for Claude")
	if err != nil {
		return nil, true, fmt.Errorf("get file data failed: %w", err)
	}
	resolvedMimeType = sharedclaude.NormalizeClaudeMimeType(resolvedMimeType)
	if resolvedMimeType == "" || resolvedMimeType == "application/octet-stream" {
		return nil, true, fmt.Errorf("cannot determine MIME type for Claude file %q", file.FileName)
	}
	block, err := sharedclaude.ClaudeMediaMessageFromResolvedFile(base64Data, resolvedMimeType)
	if err != nil {
		return nil, true, fmt.Errorf("Claude does not support file MIME type %q", resolvedMimeType)
	}
	return claudeBlockToMediaMessage(block), true, nil
}

// claudeMediaMessageFromSource resolves a generic file source (image_url,
// file_id/file_url, data URL) through the media resolver.
func claudeMediaMessageFromSource(c context.Context, source types.FileSource, reason string) (*dto.ClaudeMediaMessage, error) {
	if source == nil {
		return nil, fmt.Errorf("%s has no file source", reason)
	}
	base64Data, mimeType, err := relaymedia.ResolveBase64Data(c, source, reason)
	if err != nil {
		return nil, fmt.Errorf("get file data failed: %w", err)
	}
	mimeType = sharedclaude.NormalizeClaudeMimeType(mimeType)
	if mimeType == "" {
		return nil, fmt.Errorf("%s has no MIME type", reason)
	}
	block, err := sharedclaude.ClaudeMediaMessageFromResolvedFile(base64Data, mimeType)
	if err != nil {
		return nil, err
	}
	return claudeBlockToMediaMessage(block), nil
}

func claudeBlockToMediaMessage(block *sharedclaude.ClaudeMediaBlock) *dto.ClaudeMediaMessage {
	if block == nil {
		return nil
	}
	if block.Type == sharedclaude.ClaudeMediaBlockText {
		return &dto.ClaudeMediaMessage{
			Type: "text",
			Text: kitutil.GetPointer[string](block.Text),
		}
	}
	return &dto.ClaudeMediaMessage{
		Type: block.Type,
		Source: &dto.ClaudeMessageSource{
			Type:      "base64",
			MediaType: block.MediaType,
			Data:      block.Data,
		},
	}
}

// resolveClaudeFileMimeType determines the MIME type of an inline file: the
// declared type first, then the extension table, then content sniffing.
func resolveClaudeFileMimeType(file *dto.MessageFile) (string, error) {
	if file == nil {
		return "", errors.New("Claude file content is missing file metadata")
	}
	if mimeType := sharedclaude.NormalizeClaudeMimeType(file.MimeType); mimeType != "" && mimeType != "application/octet-stream" {
		return mimeType, nil
	}
	if ext := filepath.Ext(file.FileName); ext != "" {
		if mimeType := sharedclaude.NormalizeClaudeMimeType(relaymedia.MimeTypeByExtension(ext)); mimeType != "" && mimeType != "application/octet-stream" {
			return mimeType, nil
		}
	}
	if file.FileData != "" {
		encoded := file.FileData
		if comma := strings.Index(encoded, ","); comma >= 0 && strings.HasPrefix(strings.ToLower(strings.TrimSpace(encoded[:comma])), "data:") {
			encoded = encoded[comma+1:]
		}
		decoded, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			return "", fmt.Errorf("decode Claude file data for MIME detection failed: %w", err)
		}
		if mimeType := sharedclaude.NormalizeClaudeMimeType(http.DetectContentType(decoded)); mimeType != "" && mimeType != "application/octet-stream" {
			return mimeType, nil
		}
	}
	return "", fmt.Errorf("cannot determine MIME type for Claude file %q", file.FileName)
}
