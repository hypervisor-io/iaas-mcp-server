package tools

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/hypervisor-io/terraform-provider-iaas/client"
)

// Catalog tools: read-only lookups that back resource inputs (locations, plans,
// images, ISOs, and the Kubernetes catalog searches). These mirror the
// provider's data sources. All are read-only, so none are confirm-gated and
// none mutate anything.

func init() {
	toolRegistrars = append(toolRegistrars, registerCatalogTools)
}

// CatalogListResult is the shared output for every catalog lookup: the raw list
// plus its count. Items are returned verbatim so the agent can match on any
// field (id, name, slug, specs).
type CatalogListResult struct {
	ListMeta
	Items []map[string]any `json:"items"`
	Count int              `json:"count"`
}

func catalogResult(items []map[string]any, err error) (CatalogListResult, error) {
	if err != nil {
		return CatalogListResult{}, err
	}
	return CatalogListResult{Items: items, Count: len(items)}, nil
}

type EmptyInput struct{}

type QueryInput struct {
	Query string `json:"query,omitempty" jsonschema:"optional substring filter"`
}

type PlanGroupsInput struct {
	ListLimit
	LocationID string `json:"location_id" jsonschema:"UUID of the location"`
}

type PlansInput struct {
	ListLimit
	LocationID  string `json:"location_id" jsonschema:"UUID of the location"`
	PlanGroupID string `json:"plan_group_id" jsonschema:"UUID of the plan group"`
}

type ImagesInput struct {
	ListLimit
	Query             string `json:"query,omitempty" jsonschema:"optional substring filter"`
	LocationID        string `json:"location_id,omitempty" jsonschema:"optional location (hypervisor group) UUID to scope images"`
	HypervisorGroupID string `json:"hypervisor_group_id,omitempty" jsonschema:"deprecated alias for location_id"`
}

type K8sVpcsInput struct {
	ListLimit
	LocationID        string `json:"location_id,omitempty" jsonschema:"optional location (hypervisor group) UUID"`
	HypervisorGroupID string `json:"hypervisor_group_id,omitempty" jsonschema:"deprecated alias for location_id"`
	Query             string `json:"query,omitempty" jsonschema:"optional substring filter"`
}

type K8sSubnetsInput struct {
	ListLimit
	VPCID string `json:"vpc_id" jsonschema:"UUID of the VPC (required)"`
	Type  string `json:"type,omitempty" jsonschema:"optional subnet type: private or public"`
	Query string `json:"query,omitempty" jsonschema:"optional substring filter"`
}

func registerCatalogTools(s *mcp.Server, deps Deps) {
	Register(s, deps, Spec{Name: "user.catalog.locations", Description: "List Cloud Service locations with UUIDs and slugs."},
		func(ctx context.Context, cl *client.Client, _ AdminListInput) (CatalogListResult, error) {
			return catalogResult(cl.ListLocations(ctx))
		})
	Register(s, deps, Spec{Name: "user.catalog.plan_groups", Description: "List instance plan groups in a location."},
		func(ctx context.Context, cl *client.Client, in PlanGroupsInput) (CatalogListResult, error) {
			return catalogResult(cl.ListPlanGroups(ctx, in.LocationID))
		})
	Register(s, deps, Spec{Name: "user.catalog.plans", Description: "List instance plans in a location's plan group. The dedicated_cpu flag says whether the plan reserves whole CPU cores when an instance is created or switches to this plan. A plan with a GPU carries a gpu object (count, vendor, vram_min_gb, mode, profile, label, available: whether a server in this location can currently take it); gpu is null for a plan without a GPU."},
		func(ctx context.Context, cl *client.Client, in PlansInput) (CatalogListResult, error) {
			return catalogResult(cl.ListPlans(ctx, in.LocationID, in.PlanGroupID))
		})
	Register(s, deps, Spec{Name: "user.catalog.images", Description: "Search OS images (optionally scoped to a location)." + locationIDAliasNote},
		func(ctx context.Context, cl *client.Client, in ImagesInput) (CatalogListResult, error) {
			return catalogResult(cl.SearchImages(ctx, in.Query, resolveLocationID(in.LocationID, in.HypervisorGroupID)))
		})
	Register(s, deps, Spec{Name: "user.catalog.isos", Description: "List available ISOs. hypervisors is an array of nodes reporting a complete local file; observed presence is not a readiness guarantee."},
		func(ctx context.Context, cl *client.Client, in QueryListInput) (CatalogListResult, error) {
			return catalogResult(cl.ListISOs(ctx, in.Query))
		})

	// Kubernetes catalog searches.
	Register(s, deps, Spec{Name: "user.catalog.k8s_versions", Description: "Search available Kubernetes versions."},
		func(ctx context.Context, cl *client.Client, in QueryListInput) (CatalogListResult, error) {
			return catalogResult(cl.SearchK8sVersions(ctx, in.Query))
		})
	Register(s, deps, Spec{Name: "user.catalog.k8s_regions", Description: "Search Kubernetes-enabled regions by name or slug. Check is_available for account access."},
		func(ctx context.Context, cl *client.Client, in QueryListInput) (CatalogListResult, error) {
			return catalogResult(cl.SearchK8sRegions(ctx, in.Query))
		})
	Register(s, deps, Spec{Name: "user.catalog.k8s_worker_plans", Description: "Search Kubernetes worker node plans. Plans with a GPU are never returned (Kubernetes does not support GPU plans); every item carries gpu: null."},
		func(ctx context.Context, cl *client.Client, in QueryListInput) (CatalogListResult, error) {
			return catalogResult(cl.SearchK8sWorkerPlans(ctx, in.Query))
		})
	Register(s, deps, Spec{Name: "user.catalog.k8s_control_plane_plans", Description: "Search Kubernetes control-plane node plans. Plans with a GPU are never returned (Kubernetes does not support GPU plans); every item carries gpu: null."},
		func(ctx context.Context, cl *client.Client, in QueryListInput) (CatalogListResult, error) {
			return catalogResult(cl.SearchK8sControlPlanePlans(ctx, in.Query))
		})
	Register(s, deps, Spec{Name: "user.catalog.k8s_load_balancer_plans", Description: "Search Kubernetes load balancer plans."},
		func(ctx context.Context, cl *client.Client, in QueryListInput) (CatalogListResult, error) {
			return catalogResult(cl.SearchK8sLoadBalancerPlans(ctx, in.Query))
		})
	Register(s, deps, Spec{Name: "user.catalog.k8s_vpcs", Description: "Search VPCs available for Kubernetes clusters." + locationIDAliasNote},
		func(ctx context.Context, cl *client.Client, in K8sVpcsInput) (CatalogListResult, error) {
			return catalogResult(cl.SearchK8sVpcs(ctx, resolveLocationID(in.LocationID, in.HypervisorGroupID), in.Query))
		})
	Register(s, deps, Spec{Name: "user.catalog.k8s_subnets", Description: "Search subnets of a VPC for Kubernetes clusters."},
		func(ctx context.Context, cl *client.Client, in K8sSubnetsInput) (CatalogListResult, error) {
			return catalogResult(cl.SearchK8sSubnets(ctx, in.VPCID, in.Type, in.Query))
		})
}
