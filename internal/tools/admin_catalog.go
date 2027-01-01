package tools

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/hypervisor-io/terraform-provider-iaas/client"
)

// Admin catalog reads: plan catalogs (instance/lb/db/volume/s3), ISOs, images,
// Cloud Service locations/plan-groups, and currencies. READ-ONLY. Plan and
// currency create/update/delete are EXCLUDED (pricing/catalog mutations are
// kept off the allowlist; currency/credit changes border on billing).

func init() {
	toolRegistrars = append(toolRegistrars, registerAdminCatalogTools)
}

// AdminImageListInput carries the admin image list filters.
type AdminImageListInput struct {
	ListLimit
	Scope   string `json:"scope,omitempty" jsonschema:"catalog (default: enabled public and ownerless platform images) or all (every image the admin panel lists, private customer images and disabled ones included)"`
	Enabled string `json:"enabled,omitempty" jsonschema:"1, 0 or all; default 1, or all when scope is all"`
	Search  string `json:"search,omitempty" jsonschema:"substring of the image name, distro or version"`
	Purpose string `json:"purpose,omitempty" jsonschema:"exactly one purpose: general, load_balancer, vpn_gateway, managed_database, kubernetes_control_plane, kubernetes_worker or user"`
	Distro  string `json:"distro,omitempty" jsonschema:"distro filter such as ubuntu or debian"`
	UserID  string `json:"user_id,omitempty" jsonschema:"UUID of the owner, for customer images"`
}

func registerAdminCatalogTools(s *mcp.Server, deps Deps) {
	Register(s, deps, Spec{Name: "admin.instance_plan.list", Description: "List instance plans (admin). The dedicated_cpu flag says whether the plan reserves whole CPU cores when an instance is created or switches to this plan. A plan with a GPU carries a gpu object (count, vendor, vram_min_gb, mode, profile, label); gpu is null otherwise.", Admin: true},
		func(ctx context.Context, cl *client.Client, _ AdminListInput) (AdminListResult, error) {
			return adminList(cl.AdminListInstancePlans(ctx))
		})
	Register(s, deps, Spec{Name: "admin.instance_plan.get", Description: "Get an instance plan by UUID (admin). The dedicated_cpu flag says whether the plan reserves whole CPU cores when an instance is created or switches to this plan. A plan with a GPU carries a gpu object (count, vendor, vram_min_gb, mode, profile, label); gpu is null otherwise.", Admin: true},
		func(ctx context.Context, cl *client.Client, in AdminIDInput) (AdminItemResult, error) {
			return adminItem(cl.AdminGetInstancePlan(ctx, in.ID))
		})
	Register(s, deps, Spec{Name: "admin.iso.list", Description: "List ISOs (admin). hypervisors is an array of nodes reporting a complete local file; observed presence is not a readiness guarantee.", Admin: true},
		func(ctx context.Context, cl *client.Client, _ AdminListInput) (AdminListResult, error) {
			return adminList(cl.AdminListISOs(ctx))
		})
	Register(s, deps, Spec{Name: "admin.image.list", Description: "List images (admin). Returns every page up to limit (default 1000, max 5000; truncated:true when more rows exist). By default only the enabled platform catalog is listed (public and ownerless images, not customer images); pass scope=all for every image the admin panel lists, private customer images and disabled ones included, enabled=0|1|all to filter on the enabled flag, search for a name, distro or version substring, purpose (one value, or user for customer images) and distro to narrow it.", Admin: true},
		func(ctx context.Context, cl *client.Client, in AdminImageListInput) (AdminListResult, error) {
			return adminList(cl.AdminListImagesFiltered(ctx, client.AdminImageFilter{
				Purpose: in.Purpose, Distro: in.Distro, Scope: in.Scope, Enabled: in.Enabled, Search: in.Search, UserID: in.UserID,
			}))
		})
	Register(s, deps, Spec{Name: "admin.lb_plan.list", Description: "List load balancer plans (admin).", Admin: true},
		func(ctx context.Context, cl *client.Client, _ AdminListInput) (AdminListResult, error) {
			return adminList(cl.AdminListLbPlans(ctx))
		})
	Register(s, deps, Spec{Name: "admin.db_plan.list", Description: "List database plans (admin).", Admin: true},
		func(ctx context.Context, cl *client.Client, _ AdminListInput) (AdminListResult, error) {
			return adminList(cl.AdminListDbPlans(ctx))
		})
	Register(s, deps, Spec{Name: "admin.volume_plan.list", Description: "List volume plans (admin).", Admin: true},
		func(ctx context.Context, cl *client.Client, _ AdminListInput) (AdminListResult, error) {
			return adminList(cl.AdminListVolumePlans(ctx))
		})
	Register(s, deps, Spec{Name: "admin.s3_plan.list", Description: "List S3 plans (admin).", Admin: true},
		func(ctx context.Context, cl *client.Client, _ AdminListInput) (AdminListResult, error) {
			return adminList(cl.AdminListS3Plans(ctx))
		})
	Register(s, deps, Spec{Name: "admin.cs_location.list", Description: "List Cloud Service locations (admin).", Admin: true},
		func(ctx context.Context, cl *client.Client, _ AdminListInput) (AdminListResult, error) {
			return adminList(cl.AdminListCsLocations(ctx))
		})
	Register(s, deps, Spec{Name: "admin.cs_location.get", Description: "Get a Cloud Service location by UUID (admin).", Admin: true},
		func(ctx context.Context, cl *client.Client, in AdminIDInput) (AdminItemResult, error) {
			return adminItem(cl.AdminGetCsLocation(ctx, in.ID))
		})
	Register(s, deps, Spec{Name: "admin.cs_plan_group.list", Description: "List Cloud Service plan groups (admin).", Admin: true},
		func(ctx context.Context, cl *client.Client, _ AdminListInput) (AdminListResult, error) {
			return adminList(cl.AdminListCsPlanGroups(ctx))
		})
	Register(s, deps, Spec{Name: "admin.currency.list", Description: "List Cloud Service currencies (admin, read-only).", Admin: true},
		func(ctx context.Context, cl *client.Client, _ AdminListInput) (AdminListResult, error) {
			return adminList(cl.AdminListCurrencies(ctx))
		})
}
