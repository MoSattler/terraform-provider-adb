package provider

import (
	"context"
	"errors"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/MoSattler/terraform-provider-adb/internal/device"
)

// pkg is the resource adb_package: an app's state for one user. It keeps the state that it
// replaced and puts it back when it is removed.
type pkg struct {
	sh device.Shell
}

type packageModel struct {
	Package    types.String `tfsdk:"package"`
	User       types.Int64  `tfsdk:"user"`
	State      types.String `tfsdk:"state"`
	PriorState types.String `tfsdk:"prior_state"`
}

func newPackage() resource.Resource {
	return &pkg{}
}

func (r *pkg) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_package"
}

func (r *pkg) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "An app's state for one user of the device. The app must be on the device, " +
			"for this user or another.",
		Attributes: map[string]schema.Attribute{
			"package": schema.StringAttribute{
				Description:   "The app's package name, such as com.tailscale.ipn.",
				Required:      true,
				Validators:    []validator.String{stringvalidator.RegexMatches(device.PackageName, "must be an Android package name")},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"user": schema.Int64Attribute{
				Description:   "The user. 0 is the device's owner.",
				Optional:      true,
				Computed:      true,
				Default:       int64default.StaticInt64(0),
				Validators:    []validator.Int64{int64validator.AtLeast(0)},
				PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"state": schema.StringAttribute{
				Description: "enabled, disabled, or uninstalled: the user doesn't have the app. " +
					"Uninstalling keeps the app's data, but Android drops its keys, permission grants " +
					"and default-app choices for the user, so a later install doesn't get them back.",
				Required:   true,
				Validators: []validator.String{stringvalidator.OneOf(device.States...)},
			},
			"prior_state": schema.StringAttribute{
				Description: "The app's state before this resource set it: default (the app's own), " +
					"enabled, disabled or uninstalled. Removing the resource puts it back. An app whose " +
					"state Android set itself, such as disabled until used, can't be put back, so it is refused.",
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
		},
	}
}

func (r *pkg) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.sh = deviceOf(req.ProviderData, &resp.Diagnostics)
}

func (r *pkg) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan packageModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	name, user := plan.Package.ValueString(), plan.User.ValueInt64()
	prior, err := device.PriorState(ctx, r.sh, name, user)
	if err != nil {
		resp.Diagnostics.AddError("Can't take on the app's state", err.Error())
		return
	}
	plan.PriorState = types.StringValue(prior)
	// Saved before the change: if the change fails, OpenTofu keeps the resource as tainted, with
	// the state to put back.
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := device.SetAppState(ctx, r.sh, name, user, plan.State.ValueString()); err != nil {
		resp.Diagnostics.AddError("Can't change the app's state", err.Error())
	}
}

// Read takes the app's state on the device, so a plan shows a change made on the device. An app or
// a user that has left the device has nothing to put back, so the resource goes with it.
func (r *pkg) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state packageModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	current, err := device.AppState(ctx, r.sh, state.Package.ValueString(), state.User.ValueInt64())
	if errors.Is(err, device.ErrNotOnDevice) || errors.Is(err, device.ErrNoUser) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Can't read the app's state", err.Error())
		return
	}
	state.State = types.StringValue(current)
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

// Update changes only the state: a change of package or user replaces the resource.
func (r *pkg) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan packageModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := device.SetAppState(ctx, r.sh, plan.Package.ValueString(), plan.User.ValueInt64(), plan.State.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Can't change the app's state", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

// Delete puts back the state that the app had before. An app or a user that has left the device has
// none.
func (r *pkg) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state packageModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := device.SetAppState(ctx, r.sh, state.Package.ValueString(), state.User.ValueInt64(), state.PriorState.ValueString())
	if err != nil && !errors.Is(err, device.ErrNotOnDevice) && !errors.Is(err, device.ErrNoUser) {
		resp.Diagnostics.AddError("Can't put the app's state back", err.Error())
	}
}
