package tools

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/hypervisor-io/iaas-mcp-server/internal/iaasauth"
	"github.com/hypervisor-io/terraform-provider-iaas/client"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The pinned provider client predates route tables. Use the existing per-call RawAPI
// authentication seam until a released client exports these operations.
func init() { toolRegistrars = append(toolRegistrars, registerVPCRouteTableTools) }

type VPCRouteTableListInput struct {
	ListLimit
	VPCID string `json:"vpc_id" jsonschema:"UUID of the parent VPC"`
}
type VPCRouteTableInput struct {
	VPCID string `json:"vpc_id" jsonschema:"UUID of the parent VPC"`
	ID    string `json:"id" jsonschema:"UUID of the route table in this VPC"`
}
type CreateVPCRouteTableInput struct {
	VPCID string `json:"vpc_id" jsonschema:"UUID of the parent VPC"`
	Name  string `json:"name" jsonschema:"route table name, 1 to 100 characters"`
}
type UpdateVPCRouteTableInput struct {
	VPCID string `json:"vpc_id" jsonschema:"UUID of the parent VPC"`
	ID    string `json:"id" jsonschema:"UUID of the route table in this VPC"`
	Name  string `json:"name" jsonschema:"new route table name, 1 to 100 characters"`
}
type DeleteVPCRouteTableInput struct {
	VPCID string `json:"vpc_id" jsonschema:"UUID of the parent VPC"`
	ID    string `json:"id" jsonschema:"UUID of the route table in this VPC"`
	Confirmation
}
type CreateVPCRouteInput struct {
	VPCID           string  `json:"vpc_id" jsonschema:"UUID of the parent VPC"`
	RouteTableID    string  `json:"route_table_id" jsonschema:"UUID of the route table in this VPC"`
	DestinationCIDR string  `json:"destination_cidr" jsonschema:"canonical IPv4 destination network; 0.0.0.0/0 is supported"`
	TargetType      string  `json:"target_type" jsonschema:"natgw, vpn, instance or blackhole"`
	TargetID        *string `json:"target_id,omitempty" jsonschema:"viewable target UUID in the same VPC; omit or null for blackhole"`
}
type DeleteVPCRouteInput struct {
	VPCID        string `json:"vpc_id" jsonschema:"UUID of the parent VPC"`
	RouteTableID string `json:"route_table_id" jsonschema:"UUID of the route table in this VPC"`
	ID           string `json:"id" jsonschema:"UUID of the route in this table"`
	Confirmation
}
type AssociateVPCRouteTableInput struct {
	VPCID        string `json:"vpc_id" jsonschema:"UUID of the parent VPC"`
	RouteTableID string `json:"route_table_id" jsonschema:"UUID of the route table in this VPC"`
	SubnetID     string `json:"subnet_id" jsonschema:"UUID of a subnet in this VPC"`
}
type DisassociateVPCRouteTableInput struct {
	VPCID    string `json:"vpc_id" jsonschema:"UUID of the parent VPC"`
	SubnetID string `json:"subnet_id" jsonschema:"UUID of the subnet whose table association is cleared"`
	Confirmation
}
type EffectiveVPCRoutesInput struct {
	VPCID    string `json:"vpc_id" jsonschema:"UUID of the parent VPC"`
	SubnetID string `json:"subnet_id" jsonschema:"UUID of a subnet in this VPC"`
}
type VPCRouteTableResult struct {
	RouteTable map[string]any `json:"route_table"`
	Available  *bool          `json:"available,omitempty"`
}
type VPCRouteTableListResult struct {
	ListMeta
	RouteTables []map[string]any `json:"route_tables"`
	Count       int              `json:"count"`
	Available   *bool            `json:"available,omitempty"`
}
type VPCRouteResult struct {
	Route map[string]any `json:"route"`
}
type EffectiveVPCRoutesResult struct {
	EffectiveRoutes map[string]any `json:"effective_routes"`
	Available       *bool          `json:"available,omitempty"`
}

func routePath(parts ...string) (string, error) {
	for _, part := range parts {
		if strings.TrimSpace(part) == "" || part != strings.TrimSpace(part) || part == "." || part == ".." || strings.ContainsAny(part, "/\\?#%") {
			return "", fmt.Errorf("VPC, table, route and subnet references must be non-empty IDs without path separators")
		}
	}
	for i, part := range parts {
		parts[i] = url.PathEscape(part)
	}
	return "/" + strings.Join(parts, "/"), nil
}
func routeTableName(name string) error {
	if strings.TrimSpace(name) == "" || utf8.RuneCountInString(name) > 100 {
		return fmt.Errorf("name must contain 1 to 100 characters")
	}
	return nil
}
func routeObject(top map[string]any, key string) (map[string]any, error) {
	obj, ok := top[key].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("response did not include %s object", key)
	}
	idKey := "id"
	if key == "effective_routes" {
		idKey = "route_table_id"
	}
	id, ok := obj[idKey].(string)
	if !ok || strings.TrimSpace(id) == "" {
		return nil, fmt.Errorf("response %s has no valid %s", key, idKey)
	}
	return obj, nil
}

func routeAvailability(top map[string]any) (*bool, error) {
	value, exists := top["available"]
	if !exists {
		return nil, nil
	}
	available, ok := value.(bool)
	if !ok {
		return nil, fmt.Errorf("response available must be boolean")
	}
	return &available, nil
}

func listVPCRouteTables(ctx context.Context, raw iaasauth.RawAPISource, in VPCRouteTableListInput) (VPCRouteTableListResult, error) {
	path, err := routePath("vpc", in.VPCID, "route-tables")
	if err != nil {
		return VPCRouteTableListResult{}, err
	}
	top, err := vpcRoutingRequest(ctx, raw, http.MethodGet, path, nil)
	if err != nil {
		return VPCRouteTableListResult{}, err
	}
	rows, ok := top["route_tables"].([]any)
	if !ok {
		return VPCRouteTableListResult{}, fmt.Errorf("response did not include route_tables list")
	}
	available, err := routeAvailability(top)
	if err != nil {
		return VPCRouteTableListResult{}, err
	}
	out := VPCRouteTableListResult{Available: available, RouteTables: make([]map[string]any, 0, len(rows)), Count: len(rows)}
	for _, row := range rows {
		obj, ok := row.(map[string]any)
		if !ok {
			return VPCRouteTableListResult{}, fmt.Errorf("response included invalid route table")
		}
		if id, ok := obj["id"].(string); !ok || strings.TrimSpace(id) == "" {
			return VPCRouteTableListResult{}, fmt.Errorf("route_tables contains a table without a valid ID")
		}
		out.RouteTables = append(out.RouteTables, obj)
	}
	return out, nil
}
func createVPCRouteTable(ctx context.Context, raw iaasauth.RawAPISource, in CreateVPCRouteTableInput) (VPCRouteTableResult, error) {
	if err := routeTableName(in.Name); err != nil {
		return VPCRouteTableResult{}, err
	}
	path, err := routePath("vpc", in.VPCID, "route-tables")
	if err != nil {
		return VPCRouteTableResult{}, err
	}
	top, err := vpcRoutingRequest(ctx, raw, http.MethodPost, path, map[string]any{"name": in.Name})
	if err != nil {
		return VPCRouteTableResult{}, err
	}
	obj, err := routeObject(top, "route_table")
	return VPCRouteTableResult{RouteTable: obj}, err
}
func getVPCRouteTable(ctx context.Context, raw iaasauth.RawAPISource, in VPCRouteTableInput) (VPCRouteTableResult, error) {
	path, err := routePath("vpc", in.VPCID, "route-tables", in.ID)
	if err != nil {
		return VPCRouteTableResult{}, err
	}
	top, err := vpcRoutingRequest(ctx, raw, http.MethodGet, path, nil)
	if err != nil {
		return VPCRouteTableResult{}, err
	}
	available, err := routeAvailability(top)
	if err != nil {
		return VPCRouteTableResult{}, err
	}
	obj, err := routeObject(top, "route_table")
	return VPCRouteTableResult{RouteTable: obj, Available: available}, err
}
func updateVPCRouteTable(ctx context.Context, raw iaasauth.RawAPISource, in UpdateVPCRouteTableInput) (VPCRouteTableResult, error) {
	if err := routeTableName(in.Name); err != nil {
		return VPCRouteTableResult{}, err
	}
	path, err := routePath("vpc", in.VPCID, "route-tables", in.ID)
	if err != nil {
		return VPCRouteTableResult{}, err
	}
	top, err := vpcRoutingRequest(ctx, raw, http.MethodPatch, path, map[string]any{"name": in.Name})
	if err != nil {
		return VPCRouteTableResult{}, err
	}
	obj, err := routeObject(top, "route_table")
	return VPCRouteTableResult{RouteTable: obj}, err
}
func deleteVPCRouteTable(ctx context.Context, raw iaasauth.RawAPISource, in DeleteVPCRouteTableInput) (DeleteResult, error) {
	path, err := routePath("vpc", in.VPCID, "route-tables", in.ID)
	if err != nil {
		return DeleteResult{}, err
	}
	_, err = vpcRoutingRequest(ctx, raw, http.MethodDelete, path, nil)
	return DeleteResult{ID: in.ID, Deleted: err == nil}, err
}
func createVPCRoute(ctx context.Context, raw iaasauth.RawAPISource, in CreateVPCRouteInput) (VPCRouteResult, error) {
	if err := validateIPv4CIDR("destination_cidr", in.DestinationCIDR); err != nil {
		return VPCRouteResult{}, err
	}
	prefix, err := netip.ParsePrefix(in.DestinationCIDR)
	if err != nil || prefix.Masked().String() != in.DestinationCIDR {
		return VPCRouteResult{}, fmt.Errorf("destination_cidr must be a canonical IPv4 network without host bits")
	}
	switch in.TargetType {
	case "blackhole":
		if in.TargetID != nil {
			return VPCRouteResult{}, fmt.Errorf("blackhole routes require target_id omitted or null")
		}
	case "natgw", "vpn", "instance":
		if in.TargetID == nil || strings.TrimSpace(*in.TargetID) == "" {
			return VPCRouteResult{}, fmt.Errorf("target_id is required for %s", in.TargetType)
		}
	default:
		return VPCRouteResult{}, fmt.Errorf("target_type must be natgw, vpn, instance or blackhole")
	}
	path, err := routePath("vpc", in.VPCID, "route-tables", in.RouteTableID, "routes")
	if err != nil {
		return VPCRouteResult{}, err
	}
	body := map[string]any{"destination_cidr": in.DestinationCIDR, "target_type": in.TargetType, "target_id": in.TargetID}
	top, err := vpcRoutingRequest(ctx, raw, http.MethodPost, path, body)
	if err != nil {
		return VPCRouteResult{}, err
	}
	obj, err := routeObject(top, "route")
	return VPCRouteResult{Route: obj}, err
}
func deleteVPCRoute(ctx context.Context, raw iaasauth.RawAPISource, in DeleteVPCRouteInput) (DeleteResult, error) {
	path, err := routePath("vpc", in.VPCID, "route-tables", in.RouteTableID, "routes", in.ID)
	if err != nil {
		return DeleteResult{}, err
	}
	_, err = vpcRoutingRequest(ctx, raw, http.MethodDelete, path, nil)
	return DeleteResult{ID: in.ID, Deleted: err == nil}, err
}
func associateVPCRouteTable(ctx context.Context, raw iaasauth.RawAPISource, in AssociateVPCRouteTableInput) (VPCSubnetResult, error) {
	path, err := routePath("vpc", in.VPCID, "route-tables", in.RouteTableID, "subnets", in.SubnetID)
	if err != nil {
		return VPCSubnetResult{}, err
	}
	top, err := vpcRoutingRequest(ctx, raw, http.MethodPut, path, nil)
	if err != nil {
		return VPCSubnetResult{}, err
	}
	obj, err := routeObject(top, "subnet")
	return VPCSubnetResult{Subnet: obj}, err
}
func disassociateVPCRouteTable(ctx context.Context, raw iaasauth.RawAPISource, in DisassociateVPCRouteTableInput) (VPCSubnetResult, error) {
	path, err := routePath("vpc", in.VPCID, "subnet", in.SubnetID, "route-table")
	if err != nil {
		return VPCSubnetResult{}, err
	}
	top, err := vpcRoutingRequest(ctx, raw, http.MethodDelete, path, nil)
	if err != nil {
		return VPCSubnetResult{}, err
	}
	obj, err := routeObject(top, "subnet")
	return VPCSubnetResult{Subnet: obj}, err
}
func effectiveVPCRoutes(ctx context.Context, raw iaasauth.RawAPISource, in EffectiveVPCRoutesInput) (EffectiveVPCRoutesResult, error) {
	path, err := routePath("vpc", in.VPCID, "subnet", in.SubnetID, "effective-routes")
	if err != nil {
		return EffectiveVPCRoutesResult{}, err
	}
	top, err := vpcRoutingRequest(ctx, raw, http.MethodGet, path, nil)
	if err != nil {
		return EffectiveVPCRoutesResult{}, err
	}
	available, err := routeAvailability(top)
	if err != nil {
		return EffectiveVPCRoutesResult{}, err
	}
	obj, err := routeObject(top, "effective_routes")
	return EffectiveVPCRoutesResult{EffectiveRoutes: obj, Available: available}, err
}

const routeTableSyncDescription = " Returns committed desired state; routing applies asynchronously. sync_state is pending, applied or failed. Reads remain available and return top-level available, including false. Writes may return HTTP 409 vpc_route_tables_unavailable when routing is not eligible. Tables are unbilled."

func registerVPCRouteTableTools(s *mcp.Server, deps Deps) {
	raw := deps.RawAPI
	Register(s, deps, Spec{Name: "user.vpc_route_table.list", Description: "List route tables in a VPC, including its main table." + routeTableSyncDescription}, func(ctx context.Context, _ *client.Client, in VPCRouteTableListInput) (VPCRouteTableListResult, error) {
		return listVPCRouteTables(ctx, raw, in)
	})
	Register(s, deps, Spec{Name: "user.vpc_route_table.create", Description: "Create a VPC route table with a name of at most 100 characters." + routeTableSyncDescription}, func(ctx context.Context, _ *client.Client, in CreateVPCRouteTableInput) (VPCRouteTableResult, error) {
		return createVPCRouteTable(ctx, raw, in)
	})
	Register(s, deps, Spec{Name: "user.vpc_route_table.get", Description: "Get a VPC route table and its routes." + routeTableSyncDescription}, func(ctx context.Context, _ *client.Client, in VPCRouteTableInput) (VPCRouteTableResult, error) {
		return getVPCRouteTable(ctx, raw, in)
	})
	Register(s, deps, Spec{Name: "user.vpc_route_table.update", Description: "Rename a VPC route table." + routeTableSyncDescription}, func(ctx context.Context, _ *client.Client, in UpdateVPCRouteTableInput) (VPCRouteTableResult, error) {
		return updateVPCRouteTable(ctx, raw, in)
	})
	Register(s, deps, Spec{Name: "user.vpc_route_table.delete", Description: "Delete a route table after disassociating its subnets. The main table cannot be deleted. Requires confirm:true." + routeTableSyncDescription, Destructive: true}, func(ctx context.Context, _ *client.Client, in DeleteVPCRouteTableInput) (DeleteResult, error) {
		return deleteVPCRouteTable(ctx, raw, in)
	})
	Register(s, deps, Spec{Name: "user.vpc_route.create", Description: "Add an IPv4 route to natgw, vpn, instance or blackhole. Custom routes cannot override VPC-local, fabric or VPN managed destinations; a true 0.0.0.0/0 default is allowed. Targets require view access and the same VPC (unknown, foreign and hidden targets return identical 404 not_found). An instance requires source check disabled on its VPC interface; upload attribution by source address can then shift to another instance in the same VPC. HTTP 422 reasons: route_overlaps_vpc, route_overlaps_vpn, route_target_source_check, route_target_not_attached, route_duplicate, route_target_invalid, route_destination_invalid." + routeTableSyncDescription}, func(ctx context.Context, _ *client.Client, in CreateVPCRouteInput) (VPCRouteResult, error) {
		return createVPCRoute(ctx, raw, in)
	})
	Register(s, deps, Spec{Name: "user.vpc_route.delete", Description: "Remove a route from a VPC route table. A table without a usable default uses unreachable default. Requires confirm:true." + routeTableSyncDescription, Destructive: true}, func(ctx context.Context, _ *client.Client, in DeleteVPCRouteInput) (DeleteResult, error) {
		return deleteVPCRoute(ctx, raw, in)
	})
	Register(s, deps, Spec{Name: "user.vpc_route_table.associate_subnet", Description: "Associate a subnet with a route table in the same VPC; the server rechecks every target. The main table is represented by route_table_id:null on the subnet." + routeTableSyncDescription}, func(ctx context.Context, _ *client.Client, in AssociateVPCRouteTableInput) (VPCSubnetResult, error) {
		return associateVPCRouteTable(ctx, raw, in)
	})
	Register(s, deps, Spec{Name: "user.vpc_route_table.disassociate_subnet", Description: "Clear a subnet's route table association, restoring VPC main-table inheritance. Requires confirm:true." + routeTableSyncDescription, Destructive: true}, func(ctx context.Context, _ *client.Client, in DisassociateVPCRouteTableInput) (VPCSubnetResult, error) {
		return disassociateVPCRouteTable(ctx, raw, in)
	})
	Register(s, deps, Spec{Name: "user.vpc_subnet.effective_routes", Description: "Read a subnet's desired effective routes, including local and managed destinations, with sync_state and revision. Without a usable custom default the result includes unreachable default; it never falls through to a platform default. Hidden target IDs and next-hop addresses are redacted." + routeTableSyncDescription}, func(ctx context.Context, _ *client.Client, in EffectiveVPCRoutesInput) (EffectiveVPCRoutesResult, error) {
		return effectiveVPCRoutes(ctx, raw, in)
	})
}

func vpcRoutingRequest(ctx context.Context, raw iaasauth.RawAPISource, method, path string, body any) (map[string]any, error) {
	if raw == nil {
		return nil, fmt.Errorf("VPC routing transport not configured")
	}
	endpoint, token, timeout, insecure, err := raw(ctx)
	if err != nil {
		return nil, fmt.Errorf("authentication required: %w", err)
	}
	var requestBody io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		requestBody = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(endpoint, "/")+path, requestBody)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	httpClient := &http.Client{Timeout: timeout, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}
	if insecure {
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
		httpClient.Transport = transport
		defer transport.CloseIdleConnections()
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	var top map[string]any
	decodeErr := json.Unmarshal(data, &top)
	if decodeErr != nil && resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil, fmt.Errorf("decoding VPC routing response: %w", decodeErr)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || top["success"] == false {
		status := resp.StatusCode
		if status >= 200 && status < 300 {
			status = http.StatusBadRequest
		}
		message, _ := top["message"].(string)
		if message == "" {
			message = http.StatusText(status)
		}
		reason, _ := top["reason"].(string)
		fieldErrors := make(map[string][]string)
		if fields, ok := top["errors"].(map[string]any); ok {
			for field, values := range fields {
				if values, ok := values.([]any); ok {
					for _, value := range values {
						if text, ok := value.(string); ok {
							fieldErrors[field] = append(fieldErrors[field], text)
						}
					}
				}
			}
		}
		return nil, &client.APIError{Status: status, Message: message, Reason: reason, RequestID: resp.Header.Get("X-Request-Id"), FieldErrors: fieldErrors}
	}
	if top["success"] != true {
		return nil, fmt.Errorf("VPC routing response did not confirm success")
	}
	return top, nil
}
