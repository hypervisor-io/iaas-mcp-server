package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/hypervisor-io/terraform-provider-iaas/client"
)

// VPC subnet tools, mirroring the iaas_vpc_subnet resource. A subnet is a child
// of a VPC (vpc_id in every path). All writes are synchronous. cidr is set at
// create and immutable; name and route table association are mutable on update.

func init() {
	toolRegistrars = append(toolRegistrars, registerVPCSubnetTools)
}

type CreateVPCSubnetInput struct {
	VPCID        string  `json:"vpc_id" jsonschema:"UUID of the parent VPC"`
	Cidr         string  `json:"cidr" jsonschema:"IPv4 CIDR for the subnet, e.g. 10.0.1.0/24"`
	Name         string  `json:"name,omitempty" jsonschema:"optional name"`
	Type         string  `json:"type,omitempty" jsonschema:"public or private"`
	RouteTableID *string `json:"route_table_id,omitempty" jsonschema:"optional route table UUID in the same VPC; null selects main inheritance; omit to use the default"`
	present      map[string]bool
}

type GetVPCSubnetInput struct {
	VPCID string `json:"vpc_id" jsonschema:"UUID of the parent VPC"`
	ID    string `json:"id" jsonschema:"UUID of the subnet"`
}

type ListVPCSubnetsInput struct {
	ListLimit
	VPCID string `json:"vpc_id" jsonschema:"UUID of the parent VPC"`
}

type UpdateVPCSubnetInput struct {
	VPCID        string  `json:"vpc_id" jsonschema:"UUID of the parent VPC"`
	ID           string  `json:"id" jsonschema:"UUID of the subnet"`
	Name         *string `json:"name,omitempty" jsonschema:"optional new subnet name; omit to preserve"`
	RouteTableID *string `json:"route_table_id,omitempty" jsonschema:"route table UUID in this VPC; explicit null clears to main inheritance; omission preserves the association"`
	present      map[string]bool
}

// Presence tracking distinguishes omitted association fields from an explicit JSON null.
func (in *CreateVPCSubnetInput) UnmarshalJSON(data []byte) error {
	type plain CreateVPCSubnetInput
	var decoded plain
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	*in = CreateVPCSubnetInput(decoded)
	in.present = make(map[string]bool, len(fields))
	for key := range fields {
		in.present[key] = true
	}
	return nil
}
func (in *UpdateVPCSubnetInput) UnmarshalJSON(data []byte) error {
	type plain UpdateVPCSubnetInput
	var decoded plain
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	*in = UpdateVPCSubnetInput(decoded)
	in.present = make(map[string]bool, len(fields))
	for key := range fields {
		in.present[key] = true
	}
	return nil
}

type DeleteVPCSubnetInput struct {
	VPCID string `json:"vpc_id" jsonschema:"UUID of the parent VPC"`
	ID    string `json:"id" jsonschema:"UUID of the subnet to delete"`
	Confirmation
}

type VPCSubnetResult struct {
	Subnet map[string]any `json:"subnet"`
}

func createVPCSubnet(ctx context.Context, cl *client.Client, in CreateVPCSubnetInput) (VPCSubnetResult, error) {
	if _, err := routePath("vpc", in.VPCID); err != nil {
		return VPCSubnetResult{}, err
	}
	body := map[string]any{"cidr": in.Cidr}
	if in.Name != "" {
		body["name"] = in.Name
	}
	if in.Type != "" {
		body["type"] = in.Type
	}
	if in.RouteTableID != nil {
		if _, err := routePath(*in.RouteTableID); err != nil {
			return VPCSubnetResult{}, err
		}
		body["route_table_id"] = *in.RouteTableID
	} else if in.present["route_table_id"] {
		body["route_table_id"] = nil
	}
	obj, err := cl.CreateVPCSubnet(ctx, in.VPCID, body)
	if err != nil {
		return VPCSubnetResult{}, err
	}
	return VPCSubnetResult{Subnet: obj}, nil
}

func getVPCSubnet(ctx context.Context, cl *client.Client, in GetVPCSubnetInput) (VPCSubnetResult, error) {
	if _, err := routePath("vpc", in.VPCID, "subnet", in.ID); err != nil {
		return VPCSubnetResult{}, err
	}
	obj, err := cl.GetVPCSubnet(ctx, in.VPCID, in.ID)
	if err != nil {
		return VPCSubnetResult{}, err
	}
	return VPCSubnetResult{Subnet: obj}, nil
}

func listVPCSubnets(ctx context.Context, cl *client.Client, in ListVPCSubnetsInput) (ItemsResult, error) {
	if _, err := routePath("vpc", in.VPCID); err != nil {
		return ItemsResult{}, err
	}
	return itemsResult(cl.ListVPCSubnets(ctx, in.VPCID))
}

func updateVPCSubnet(ctx context.Context, cl *client.Client, in UpdateVPCSubnetInput) (VPCSubnetResult, error) {
	if _, err := routePath("vpc", in.VPCID, "subnet", in.ID); err != nil {
		return VPCSubnetResult{}, err
	}
	body := map[string]any{}
	if in.Name != nil {
		if strings.TrimSpace(*in.Name) == "" {
			return VPCSubnetResult{}, fmt.Errorf("name must not be empty")
		}
		body["name"] = *in.Name
	} else if in.present["name"] {
		return VPCSubnetResult{}, fmt.Errorf("name must not be null")
	}
	if in.RouteTableID != nil {
		if _, err := routePath(*in.RouteTableID); err != nil {
			return VPCSubnetResult{}, err
		}
		body["route_table_id"] = *in.RouteTableID
	} else if in.present["route_table_id"] {
		body["route_table_id"] = nil
	}
	if len(body) == 0 {
		return VPCSubnetResult{}, fmt.Errorf("provide name or route_table_id; use null to clear the association")
	}
	obj, err := cl.UpdateVPCSubnet(ctx, in.VPCID, in.ID, body)
	if err != nil {
		return VPCSubnetResult{}, err
	}
	return VPCSubnetResult{Subnet: obj}, nil
}

func deleteVPCSubnet(ctx context.Context, cl *client.Client, in DeleteVPCSubnetInput) (DeleteResult, error) {
	if _, err := routePath("vpc", in.VPCID, "subnet", in.ID); err != nil {
		return DeleteResult{}, err
	}
	if err := cl.DeleteVPCSubnet(ctx, in.VPCID, in.ID); err != nil {
		return DeleteResult{}, err
	}
	return DeleteResult{ID: in.ID, Deleted: true}, nil
}

func registerVPCSubnetTools(s *mcp.Server, deps Deps) {
	Register(s, deps, Spec{Name: "user.vpc_subnet.create", Description: "Create a subnet in a VPC. Optional route_table_id selects a table in the same VPC; explicit null inherits the main table. Selecting a table requires custom routing support (409 vpc_route_tables_unavailable)."}, createVPCSubnet)
	Register(s, deps, Spec{Name: "user.vpc_subnet.list", Description: "List the subnets of a VPC."}, listVPCSubnets)
	Register(s, deps, Spec{Name: "user.vpc_subnet.get", Description: "Get a VPC subnet by UUID."}, getVPCSubnet)
	Register(s, deps, Spec{Name: "user.vpc_subnet.update", Description: "Update a subnet name or route table association. Omit route_table_id to preserve it; explicit null clears to VPC main-table inheritance. Applying routing is asynchronous, observe user.vpc_subnet.effective_routes for sync_state. Foreign or hidden table references return 404 not_found; unsupported locations return 409 vpc_route_tables_unavailable."}, updateVPCSubnet)
	Register(s, deps, Spec{
		Name:        "user.vpc_subnet.delete",
		Description: "Delete a VPC subnet. DESTRUCTIVE: requires \"confirm\": true.",
		Destructive: true,
	}, deleteVPCSubnet)
}
