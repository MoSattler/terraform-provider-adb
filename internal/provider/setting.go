package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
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

// setting is the resource adb_setting: one value in Android's settings. It keeps the value
// that it replaced and puts it back when it is removed.
type setting struct {
	sh device.Shell
}

type settingModel struct {
	Namespace  types.String `tfsdk:"namespace"`
	User       types.Int64  `tfsdk:"user"`
	Key        types.String `tfsdk:"key"`
	Value      types.String `tfsdk:"value"`
	PriorValue types.String `tfsdk:"prior_value"`
}

func newSetting() resource.Resource {
	return &setting{}
}

func (r *setting) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_setting"
}

func (r *setting) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "A value in Android's settings: what `adb shell settings get` reads.",
		Attributes: map[string]schema.Attribute{
			"namespace": schema.StringAttribute{
				Description:   "The table: global for the device's settings, secure or system for a user's.",
				Required:      true,
				Validators:    []validator.String{stringvalidator.OneOf(device.Namespaces...)},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"user": schema.Int64Attribute{
				Description:   "The user whose setting it is. 0 is the device's owner. Leave it out for global settings.",
				Optional:      true,
				Computed:      true,
				Default:       int64default.StaticInt64(0),
				Validators:    []validator.Int64{int64validator.AtLeast(0)},
				PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"key": schema.StringAttribute{
				Description:   "The setting's name, such as always_on_vpn_app.",
				Required:      true,
				Validators:    []validator.String{stringvalidator.RegexMatches(device.SettingKey, "must be a setting's name")},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"value": schema.StringAttribute{
				Description: "The setting's value. It can't be " + device.Unset + ", which reads as no value.",
				Required:    true,
				Validators:  []validator.String{stringvalidator.NoneOf(device.Unset)},
			},
			"prior_value": schema.StringAttribute{
				Description: "The value that the device had before this resource set it, or null " +
					"if it had none. Removing the resource puts it back.",
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
		},
	}
}

func (r *setting) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.sh = deviceOf(req.ProviderData, &resp.Diagnostics)
}

// ValidateConfig refuses a user for a global setting, which is the device's.
func (r *setting) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var config settingModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if config.Namespace.ValueString() == "global" && !config.User.IsNull() && !config.User.IsUnknown() && config.User.ValueInt64() != 0 {
		resp.Diagnostics.AddAttributeError(path.Root("user"), "A global setting has no user",
			"Global settings are the device's, not a user's: leave user out.")
	}
}

func (r *setting) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan settingModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ns, user, key := plan.Namespace.ValueString(), plan.User.ValueInt64(), plan.Key.ValueString()
	prior, set, err := device.Setting(ctx, r.sh, ns, user, key)
	if err != nil {
		resp.Diagnostics.AddError("Can't read the setting", err.Error())
		return
	}
	plan.PriorValue = types.StringNull()
	if set {
		plan.PriorValue = types.StringValue(prior)
	}
	// Saved before the change: if the change fails, OpenTofu keeps the resource as tainted, with
	// the value to put back.
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := device.SetSetting(ctx, r.sh, ns, user, key, plan.Value.ValueString(), true); err != nil {
		resp.Diagnostics.AddError("Can't change the setting", err.Error())
	}
}

// Read takes the device's value, so a plan shows a change made on the device.
func (r *setting) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state settingModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	value, set, err := device.Setting(ctx, r.sh, state.Namespace.ValueString(), state.User.ValueInt64(), state.Key.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Can't read the setting", err.Error())
		return
	}
	state.Value = types.StringNull()
	if set {
		state.Value = types.StringValue(value)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

// Update changes only the value: a change of namespace, user or key replaces the resource.
func (r *setting) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan settingModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := device.SetSetting(ctx, r.sh, plan.Namespace.ValueString(), plan.User.ValueInt64(),
		plan.Key.ValueString(), plan.Value.ValueString(), true)
	if err != nil {
		resp.Diagnostics.AddError("Can't change the setting", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

// Delete puts back the value that the setting had before.
func (r *setting) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state settingModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := device.SetSetting(ctx, r.sh, state.Namespace.ValueString(), state.User.ValueInt64(),
		state.Key.ValueString(), state.PriorValue.ValueString(), !state.PriorValue.IsNull())
	if err != nil {
		resp.Diagnostics.AddError("Can't put the setting back", err.Error())
	}
}
