package tools

import (
	"context"
	"encoding/base64"
	"fmt"
	"path"
	"strings"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

// Mail attachments, both directions, routed through the vault.
//
// The design rule is that attachment bytes never enter the conversation.
// Outbound, the model names a vault path and the engine reads, base64s, and
// posts the bytes server-side. Inbound, the engine writes the bytes into the
// vault and hands back a path. Either way the model reasons about filenames
// and sizes, not payloads — a 2 MB PDF costs a path, not 2.7 MB of base64 that
// would blow the context window and that most providers would reject anyway.

const (
	// Mirrors the mail service's compose limits (MAX_COMPOSE_ATTACHMENT_COUNT
	// and MAX_COMPOSE_ATTACHMENTS_TOTAL_BYTES).
	// Enforced engine-side so an oversize send fails before we read 20 MB out
	// of the vault and base64 it, rather than after the server 400s.
	mailMaxAttachmentCount      = 20
	mailMaxAttachmentTotalBytes = 20 << 20
)

// mailAttachmentsSpec is the shared JSON schema for the outbound `attachments`
// parameter on syscall.mail.send and syscall.mail.reply.
func mailAttachmentsSpec() map[string]any {
	return map[string]any{
		"type": "array",
		"description": "Files to attach, each named by a VAULT PATH. The engine reads the bytes server-side — " +
			"never paste file contents or base64 here. Max 20 files, 20MB total. " +
			"You can only attach something already in the vault; capture it first if it is not.",
		"items": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path":       map[string]any{"type": "string", "description": "Vault document path, e.g. \"invoices/2026-03.pdf\""},
				"collection": map[string]any{"type": "string", "description": "Collection name or id; defaults to the agent's default collection"},
				"filename":   map[string]any{"type": "string", "description": "Optional name the recipient sees; defaults to the path's basename"},
			},
			"required": []string{"path"},
		},
	}
}

// resolveVaultAttachments turns the model's list of vault paths into the
// {filename, content_type, content_base64} objects the mail service's
// OutboundAttachmentIn expects.
//
// Returns (nil, nil) when nothing was requested, so callers can leave the
// outbound body untouched and stay byte-identical to the pre-attachment
// behaviour that existing mail agents already depend on.
func resolveVaultAttachments(ctx context.Context, vc *VaultContext, raw any) ([]map[string]any, *types.ToolResult) {
	items, ok := raw.([]any)
	if !ok || len(items) == 0 {
		return nil, nil
	}
	if vc == nil {
		// Registration does not depend on the vault, so the tool is present but
		// this one capability is not. Say which, rather than vanishing.
		return nil, &types.ToolResult{
			Output:   "mail: attachments require a vault binding; this agent has none. Send the message without attachments.",
			ExitCode: 1,
		}
	}
	if len(items) > mailMaxAttachmentCount {
		return nil, &types.ToolResult{
			Output:   fmt.Sprintf("mail: too many attachments (%d); the limit is %d", len(items), mailMaxAttachmentCount),
			ExitCode: 1,
		}
	}

	out := make([]map[string]any, 0, len(items))
	var total int64
	for i, item := range items {
		entry, ok := item.(map[string]any)
		if !ok {
			return nil, &types.ToolResult{Output: fmt.Sprintf("mail: attachments[%d] must be an object", i), ExitCode: 1}
		}
		docPath := strings.TrimSpace(stringParam(entry, "path"))
		if docPath == "" {
			return nil, &types.ToolResult{Output: fmt.Sprintf("mail: attachments[%d].path is required", i), ExitCode: 1}
		}
		collection := strings.TrimSpace(stringParam(entry, "collection"))

		// The security check. Without it, syscall.mail.send is a way to mail the
		// password book or a dialog transcript to an arbitrary address, straight
		// around the deny-list that syscall.vault.* enforces.
		if refused := vc.guardCollection(ctx, collection); refused != nil {
			return nil, refused
		}
		cid, err := vc.resolveCollection(ctx, collection)
		if err != nil {
			return nil, vaultErr(err)
		}

		stat, err := vc.statDoc(ctx, cid, docPath)
		if err != nil {
			return nil, vaultErr(err)
		}
		if stat.IsEncrypted {
			// content=raw returns ciphertext for an encrypted document, with no
			// decryption. Attaching it would mail the recipient garbage.
			return nil, &types.ToolResult{
				Output:   fmt.Sprintf("mail: %q is encrypted and cannot be attached; only unencrypted vault documents can be sent", docPath),
				ExitCode: 1,
			}
		}
		total += stat.SizeBytes
		if total > mailMaxAttachmentTotalBytes {
			return nil, &types.ToolResult{
				Output: fmt.Sprintf("mail: attachments total %d bytes, over the %d byte limit",
					total, int64(mailMaxAttachmentTotalBytes)),
				ExitCode: 1,
			}
		}

		doc, err := vc.doRaw(ctx, cid, docPath, mailMaxAttachmentTotalBytes)
		if err != nil {
			return nil, vaultErr(err)
		}

		filename := strings.TrimSpace(stringParam(entry, "filename"))
		if filename == "" {
			filename = path.Base(docPath)
		}
		contentType := doc.MimeType
		if contentType == "" {
			contentType = stat.MimeType
		}
		if contentType == "" {
			contentType = "application/octet-stream"
		}
		out = append(out, map[string]any{
			"filename":       filename,
			"content_type":   contentType,
			"content_base64": base64.StdEncoding.EncodeToString(doc.Bytes),
		})
	}
	return out, nil
}
