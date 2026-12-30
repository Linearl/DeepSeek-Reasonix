package historycatalog

import (
	"crypto/sha256"
	"encoding/hex"

	"reasonix/internal/agent"
	"reasonix/internal/provider"
)

// The caller owns the read batch so its timing includes the index update.
func (c *Catalog) loadIndexMessages(reads *agent.StartupReads, path, digest string) ([]provider.Message, string, error) {
	session, err := reads.LoadSession(path)
	c.stats.fullReloads.Add(1)
	if err != nil {
		return nil, digest, err
	}
	messages := session.Snapshot()
	if digest == "" {
		h := sha256.New()
		for _, doc := range documents(messages) {
			_, _ = h.Write([]byte(doc.terms))
			_, _ = h.Write([]byte{0})
		}
		digest = hex.EncodeToString(h.Sum(nil))
	}
	return messages, digest, nil
}
