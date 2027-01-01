package service

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/crypto"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Projects lists the tenant's projects (to pick one for an endpoint).
type Projects interface {
	List(ctx context.Context) ([]*projectmodel.Project, error)
}

// EndpointStore keeps the model endpoints (storage.EndpointStorage). Put,
// Delete and List are those of the caller in ctx.
type EndpointStore interface {
	Put(ctx context.Context, e *model.Endpoint) error
	Delete(ctx context.Context, projectID bson.ObjectID) error
	List(ctx context.Context) ([]*model.Endpoint, error)
	ForProject(ctx context.Context, tenantID, ownerID string, projectID bson.ObjectID) (*model.Endpoint, error)
}

// Endpoints manages the projects' model endpoints (HERO-158).
type Endpoints struct {
	store    EndpointStore
	projects Projects
	keys     *crypto.Keyring
	// production refuses cleartext http even to localhost (HERO-217).
	production bool
}

// SetProduction makes CheckBaseURL refuse http://localhost: a production
// hub has no model gateway on its own loopback, and a cleartext endpoint
// there could only be a mistake or a probe.
func (e *Endpoints) SetProduction(on bool) { e.production = on }

// PurposeEndpointKey is what a project's model key is sealed for; the record
// is the endpoint's identity (one per project and person), so a key
// copied to another project's endpoint does not open (HERO-268).
const PurposeEndpointKey = "endpoint.key"

// EndpointRecord is the record ownerID's model key of a project is sealed for:
// tenant/project, and in a shared tenant also the owner. In a personal tenant
// it is what it was before shared tenants, so older keys still open.
func EndpointRecord(tenantID, ownerID string, projectID bson.ObjectID) string {
	if ownerID == "" || ownerID == tenantID {
		return tenantID + "/" + projectID.Hex()
	}
	return tenantID + "/" + projectID.Hex() + "/" + ownerID
}

// NewEndpoints creates the endpoint service; keys is the ENCRYPTION_KEY keyring.
func NewEndpoints(store EndpointStore, projects Projects, keys *crypto.Keyring) *Endpoints {
	return &Endpoints{store: store, projects: projects, keys: keys}
}

// vmHostIP is the host's address on Apple container's default network: the
// agent's sandbox reaches the runner's own services there, so a model
// endpoint must never point at it.
const vmHostIP = "192.168.64.1"

// CheckBaseURL accepts https URLs only (a model key must not go out in
// clear), http only for localhost and not when production is set. Hosts
// that are the cloud metadata service, any link-local or unspecified
// address, or the sandbox's host address are refused whatever the scheme
// (HERO-217). Names are not resolved here: this guards the literal URL.
func CheckBaseURL(raw string, production bool) (string, error) {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	// The runner keeps base and key in one space-separated keychain line
	// written through `security -i`: no spaces, quotes or backslashes.
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.ContainsAny(raw, " \t\r\n\"'\\`") {
		return "", errx.Validation("base URL must look like https://gateway.example.com")
	}
	if forbiddenEndpointHost(u.Hostname()) {
		return "", errx.Validation("base URL must not point at a link-local, metadata or sandbox-host address")
	}
	local := u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1"
	if u.Scheme != "https" && (u.Scheme != "http" || !local || production) {
		return "", errx.Validation("base URL must use https")
	}
	return strings.TrimRight(u.Scheme+"://"+u.Host+u.Path, "/"), nil
}

// forbiddenEndpointHost reports hosts a model endpoint must never name.
func forbiddenEndpointHost(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if host == "metadata.google.internal" {
		return true
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	// Compared as addresses: [::ffff:192.168.64.1] is the sandbox host too (HERO-362).
	if hostIP := net.ParseIP(vmHostIP); hostIP != nil && ip.Equal(hostIP) {
		return true
	}
	return ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified()
}

// Set stores the caller's endpoint of the project with key projectKey.
func (e *Endpoints) Set(ctx context.Context, projectKey, baseURL, key string) error {
	base, err := CheckBaseURL(baseURL, e.production)
	if err != nil {
		return err
	}
	key = strings.TrimSpace(key)
	if len(key) < 8 || len(key) > 500 || strings.ContainsAny(key, " \r\n\t") {
		return errx.Validation("the key must be 8 to 500 characters without spaces")
	}
	p, err := e.project(ctx, projectKey)
	if err != nil {
		return err
	}
	tenantID, owner := tenant.MustGet(ctx), caller(ctx)
	enc, err := e.keys.Seal(key, PurposeEndpointKey, EndpointRecord(tenantID, owner, p.ID))
	if err != nil {
		return fmt.Errorf("encrypt endpoint key: %w", err)
	}
	return e.store.Put(ctx, &model.Endpoint{
		TenantID: tenantID, OwnerID: owner, ProjectID: p.ID, ProjectKey: p.Key,
		BaseURL: base, KeyEnc: enc, KeyLast4: key[len(key)-4:], UpdatedAt: utc.Now(),
	})
}

// Clear removes the caller's endpoint of a project.
func (e *Endpoints) Clear(ctx context.Context, projectKey string) error {
	p, err := e.project(ctx, projectKey)
	if err != nil {
		return err
	}
	return e.store.Delete(ctx, p.ID)
}

// List returns the caller's endpoints (key never decrypted).
func (e *Endpoints) List(ctx context.Context) ([]*model.Endpoint, error) { return e.store.List(ctx) }

// Projects lists the tenant's projects for the form.
func (e *Endpoints) Projects(ctx context.Context) ([]*projectmodel.Project, error) {
	return e.projects.List(ctx)
}

// Resolve returns base URL and key for a run ownerID started in projectID;
// ok=false when they have none there (the runner then tries its own host endpoint).
func (e *Endpoints) Resolve(ctx context.Context, tenantID, ownerID string, projectID bson.ObjectID) (base, key string, ok bool, err error) {
	ep, err := e.store.ForProject(ctx, tenantID, ownerID, projectID)
	if errors.Is(err, storage.ErrNoEndpoint) {
		return "", "", false, nil
	}
	if err != nil {
		return "", "", false, err
	}
	key, err = e.keys.Open(ep.KeyEnc, PurposeEndpointKey, EndpointRecord(tenantID, ownerID, projectID))
	if err != nil {
		return "", "", false, fmt.Errorf("decrypt endpoint key: %w", err)
	}
	return ep.BaseURL, key, true, nil
}

func (e *Endpoints) project(ctx context.Context, key string) (*projectmodel.Project, error) {
	ps, err := e.projects.List(ctx)
	if err != nil {
		return nil, err
	}
	for _, p := range ps {
		if strings.EqualFold(p.Key, strings.TrimSpace(key)) {
			return p, nil
		}
	}
	return nil, errx.NotFound("no project " + key)
}
