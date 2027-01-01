package handlers

import (
	"context"

	"github.com/gofiber/fiber/v3"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/logctx"
)

// SecretSource gives the run secrets sealed for one runner (HERO-166).
type SecretSource interface {
	SealedFor(ctx context.Context, rn *model.Runner, taskID bson.ObjectID) (map[string]string, error)
}

// SecretMarker records that a run got secrets (HERO-267).
type SecretMarker interface {
	MarkHadSecrets(ctx context.Context, tenantID string, runID bson.ObjectID) error
}

// SetSecrets turns on run secrets in the lease reply.
func (h *Handler) SetSecrets(s SecretSource) { h.secrets = s }

// SetSecretMarker sets where a run that got secrets is recorded. Without
// one, secrets are not handed out at all (fail closed).
func (h *Handler) SetSecretMarker(m SecretMarker) { h.secretMark = m }

// sealedSecrets is the lease reply's secrets: the blobs sealed for the
// leasing runner. A lookup that fails is logged and the run goes out without
// them; the runner then fails the run by name if its recipe needs one, which
// is better than holding a leased run.
func (h *Handler) sealedSecrets(c fiber.Ctx, r *model.Run) map[string]string {
	if h.secrets == nil {
		return nil
	}
	out, err := h.secrets.SealedFor(c.Context(), FromContext(c.Context()), r.TaskID)
	if err != nil {
		logctx.L(c.Context(), h.log).Error("sealed run secrets for the lease", zap.String("run", r.ID.Hex()), zap.Error(err))
		return nil
	}
	if len(out) == 0 {
		return nil
	}
	// Mark the run before the secrets leave: if the mark cannot be stored,
	// the run goes without them rather than with secrets nobody knows of.
	if h.secretMark == nil {
		logctx.L(c.Context(), h.log).Error("run secrets withheld: no secret marker wired", zap.String("run", r.ID.Hex()))
		return nil
	}
	if err := h.secretMark.MarkHadSecrets(c.Context(), r.TenantID, r.ID); err != nil {
		logctx.L(c.Context(), h.log).Error("run secrets withheld: mark the run", zap.String("run", r.ID.Hex()), zap.Error(err))
		return nil
	}
	return out
}

// ListRunners lists the tenant's runners that are not revoked: the run
// secrets page and sealing need them (their public keys).
func (h *Handler) ListRunners(ctx context.Context) ([]*model.Runner, error) {
	return h.svc.List(ctx)
}

// SecretMarkerStore is what SetSecretMarker was given; MCP asks it whether
// a run got secrets (HERO-290).
func (h *Handler) SecretMarkerStore() SecretMarker { return h.secretMark }
