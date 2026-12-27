package pgstore

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/tkodcumpeg4/zorven/server/store"
)

var _ store.DeviceSpecsStore = (*Store)(nil)

// SetClientSpecs, istemcinin donanim ozetini yazar; specs nil ise siler. Kiraci kosulu cagiranin oturumundandir.
func (s *Store) SetClientSpecs(ctx context.Context, tenantID, clientID string, specs *store.ClientSpecs) error {
	var v any
	if specs != nil {
		b, err := json.Marshal(specs)
		if err != nil {
			return fmt.Errorf("donanim ozeti kodlanamadi: %w", err)
		}
		v = b
	}
	_, err := s.pool.Exec(ctx,
		`UPDATE clients SET specs = $3::jsonb, specs_at = CASE WHEN $3::jsonb IS NULL THEN NULL ELSE now() END
		 WHERE id = $1 AND tenant_id = $2`, clientID, tenantID, v)
	if err != nil {
		return fmt.Errorf("donanim ozeti kaydedilemedi: %w", err)
	}
	return nil
}
