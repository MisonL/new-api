package claude

import (
	"context"
	"encoding/base64"
	"fmt"
	"strings"

	relaymedia "github.com/QuantumNous/new-api/relaykit/relayconvert/internal/media"
	"github.com/QuantumNous/new-api/relaykit/types"
)

// ClaudeMediaMessageFromResolvedFile maps a resolved (base64, mimeType) pair
// onto the Claude content block it can carry, or reports that the MIME type is
// unsupported. It is the protocol-level piece of the host's media dispatch:
// text files become text blocks, PDFs become documents, images become image
// blocks, and everything else is an error instead of a silently degraded
// image block.
//
// The base64Data input is already resolved (the caller went through the media
// resolver); mimeType is normalized here: parameters after ";" are dropped and
// the value is lowercased and trimmed, so "IMAGE/PNG; charset=x" and
// "image/png" dispatch identically.
func ClaudeMediaMessageFromResolvedFile(base64Data string, mimeType string) (*ClaudeMediaBlock, error) {
	mimeType = NormalizeClaudeMimeType(mimeType)
	if mimeType == "" {
		return nil, fmt.Errorf("file has no MIME type")
	}
	if strings.HasPrefix(mimeType, "text/") {
		decoded, err := base64.StdEncoding.DecodeString(base64Data)
		if err != nil {
			return nil, fmt.Errorf("decode text file failed: %w", err)
		}
		return &ClaudeMediaBlock{Type: ClaudeMediaBlockText, Text: string(decoded)}, nil
	}
	if strings.HasPrefix(mimeType, "image/") {
		return &ClaudeMediaBlock{Type: ClaudeMediaBlockImage, MediaType: mimeType, Data: base64Data}, nil
	}
	if strings.HasPrefix(mimeType, "application/pdf") {
		return &ClaudeMediaBlock{Type: ClaudeMediaBlockDocument, MediaType: mimeType, Data: base64Data}, nil
	}
	return nil, fmt.Errorf("Claude does not support MIME type %q", mimeType)
}

// ClaudeMediaBlock is the resolved form of a Claude media content block, kept
// independent of dto.ClaudeMediaMessage so callers can compose it with their
// own message shapes.
type ClaudeMediaBlock struct {
	Type      string // ClaudeMediaBlockText / ClaudeMediaBlockImage / ClaudeMediaBlockDocument
	Text      string
	MediaType string
	Data      string
}

const (
	ClaudeMediaBlockText     = "text"
	ClaudeMediaBlockImage    = "image"
	ClaudeMediaBlockDocument = "document"
)

// NormalizeClaudeMimeType strips MIME parameters, lowercases and trims.
func NormalizeClaudeMimeType(mimeType string) string {
	if index := strings.Index(mimeType, ";"); index >= 0 {
		mimeType = mimeType[:index]
	}
	return strings.ToLower(strings.TrimSpace(mimeType))
}

// ResolveClaudeMediaBlock resolves an OpenAI media content part onto a Claude
// media block via the registered media resolver. It returns (nil, handled,
// nil) when the caller must fall back to the file-source path (an inline
// file_data is decoded first), mirroring the host's handled flag.
//
// Fail-closed rules, ported from the host converter:
//   - a nil file source is an error, not a silent skip;
//   - unsupported content types (input_audio, video_url, unknown) are errors.
func ResolveClaudeMediaBlock(c context.Context, source types.FileSource, reason string) (*ClaudeMediaBlock, error) {
	if source == nil {
		return nil, fmt.Errorf("%s has no file source", reason)
	}
	base64Data, mimeType, err := relaymedia.ResolveBase64Data(c, source, reason)
	if err != nil {
		return nil, fmt.Errorf("get file data failed: %w", err)
	}
	return ClaudeMediaMessageFromResolvedFile(base64Data, mimeType)
}
