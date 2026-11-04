package application

import (
	"encoding/hex"
	"encoding/json"
	"securetunnel/internal/domain"
	"strings"
)

// ProposeWithManifest is private to the owner runtime, which resolves staged IDs.
// The public Call decoder never accepts externally supplied manifests.
func (s *Service) ProposeWithManifest(method string, raw json.RawMessage, m domain.Manifest) (domain.Proposal, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ended {
		return domain.Proposal{}, failure("SESSION_ENDED", "Session ended.")
	}
	s.expireLocked()
	if method != "propose_question" && method != "propose_reply" {
		return domain.Proposal{}, failure("INVALID_PARAMS", "Invalid attachment proposal.")
	}
	return s.proposeLocked("owner", "", method, raw, &m)
}
func cloneManifest(m *domain.Manifest) *domain.Manifest {
	if m == nil {
		return nil
	}
	c := *m
	c.Items = append([]domain.Attachment{}, m.Items...)
	return &c
}
func validateManifest(m *domain.Manifest) error {
	if !label(m.TransferID, 256) || len(m.Items) < 1 || len(m.Items) > 20 || len(m.MessageID) > 256 {
		return failure("INVALID_PARAMS", "Invalid attachment manifest.")
	}
	var total int64
	seen := map[string]bool{}
	names := map[string]bool{}
	for _, item := range m.Items {
		hash, err := hex.DecodeString(item.SHA256)
		if !label(item.AttachmentID, 256) || seen[item.AttachmentID] || !label(item.Basename, 255) || strings.ContainsAny(item.Basename, "/\\:") || item.Basename == "." || item.Basename == ".." || names[strings.ToLower(item.Basename)] || err != nil || len(hash) != 32 || item.Bytes < 0 || item.Bytes > 2<<30 {
			return failure("INVALID_PARAMS", "Invalid attachment item.")
		}
		total += item.Bytes
		seen[item.AttachmentID] = true
		names[strings.ToLower(item.Basename)] = true
	}
	if total != m.TotalBytes {
		return failure("INVALID_PARAMS", "Manifest byte total differs.")
	}
	return nil
}

// ReserveFileMetadata bounds the combined owner snapshot. Runtime reserves a
// fixed budget for its separately bounded selection and transfer records.
func (s *Service) ReserveFileMetadata(bytes int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if bytes < 0 || s.retainedBytes+bytes > maxRetainedBytes {
		return false
	}
	s.metadataReserve = bytes
	return true
}
