package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/MoSattler/terraform-provider-adb/internal/device"
)

// wifiNetwork is the resource adb_wifi_network: a Wi-Fi network that the device has saved. It keeps
// whether the device had the network before, and forgets only one that it lacked.
type wifiNetwork struct {
	sh device.Shell
}

type wifiNetworkModel struct {
	SSID              types.String `tfsdk:"ssid"`
	Security          types.String `tfsdk:"security"`
	PasswordWO        types.String `tfsdk:"password_wo"`
	PasswordWOVersion types.String `tfsdk:"password_wo_version"`
	PriorState        types.String `tfsdk:"prior_state"`
}

func newWifiNetwork() resource.Resource {
	return &wifiNetwork{}
}

func (r *wifiNetwork) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_wifi_network"
}

func (r *wifiNetwork) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "A Wi-Fi network that the device has saved, as `adb shell cmd wifi add-network` " +
			"saves it. The device joins it when it is in range.",
		Attributes: map[string]schema.Attribute{
			"ssid": schema.StringAttribute{
				Description: "The network's name, which can't begin or end with a space.",
				Required:    true,
				Validators: []validator.String{
					stringvalidator.LengthBetween(1, 32),
					stringvalidator.RegexMatches(device.SSID, "must be printable text that doesn't begin or end with a space"),
				},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"security": schema.StringAttribute{
				Description: "The network's security: open, owe, wpa2 or wpa3. Android saves a network " +
					"by its name and security.",
				Required:      true,
				Validators:    []validator.String{stringvalidator.OneOf(device.WifiSecurities...)},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"password_wo": schema.StringAttribute{
				Description: "The password of a wpa2 or wpa3 network: 8 to 63 printable ASCII " +
					"characters. It is write-only: OpenTofu keeps it in no state or plan, so a change of " +
					"it alone changes nothing. It is needed only when the network is saved, so a plan " +
					"can go without it.",
				Optional:  true,
				WriteOnly: true,
				Sensitive: true,
			},
			"password_wo_version": schema.StringAttribute{
				Description: "Any value. A change saves the network again, with the password in password_wo.",
				Optional:    true,
			},
			"prior_state": schema.StringAttribute{
				Description: "Whether the device had the network before this resource saved it: saved or " +
					"unsaved. Removing the resource forgets a network that the device didn't have, which " +
					"disconnects a device that is on it, and leaves one that it had, with the password " +
					"saved here.",
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
		},
	}
}

func (r *wifiNetwork) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.sh = deviceOf(req.ProviderData, &resp.Diagnostics)
}

// ValidateConfig checks the password, and refuses one for an open network. Its errors don't show
// the password, as a validator's would.
func (r *wifiNetwork) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var config wifiNetworkModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if config.PasswordWO.IsNull() || config.PasswordWO.IsUnknown() {
		return
	}
	if !device.WifiPassword.MatchString(config.PasswordWO.ValueString()) {
		resp.Diagnostics.AddAttributeError(path.Root("password_wo"), "The password isn't a Wi-Fi password",
			"A Wi-Fi password is 8 to 63 printable ASCII characters.")
	}
	if !needsPassword(config.Security.ValueString()) && !config.Security.IsUnknown() {
		resp.Diagnostics.AddAttributeError(path.Root("password_wo"), "An open network has no password",
			"Only a wpa2 or wpa3 network has a password: leave password_wo out.")
	}
}

func (r *wifiNetwork) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan wifiNetworkModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	password := passwordOf(ctx, req.Config, plan.Security.ValueString(), &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	ssid, security := plan.SSID.ValueString(), plan.Security.ValueString()
	_, had, err := device.WifiNetworkID(ctx, r.sh, ssid, security)
	if err != nil {
		resp.Diagnostics.AddError("Can't read the saved Wi-Fi networks", err.Error())
		return
	}
	plan.PriorState = types.StringValue(device.Unsaved)
	if had {
		plan.PriorState = types.StringValue(device.Saved)
	}
	// Saved before the change: if the change fails, OpenTofu keeps the resource as tainted, with
	// whether to forget the network.
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := device.SaveWifiNetwork(ctx, r.sh, ssid, security, password); err != nil {
		resp.Diagnostics.AddError("Can't save the Wi-Fi network", err.Error())
	}
}

// Read checks that the device still has the network, so a plan shows one that was forgotten on the
// device. The provider can't read a saved password.
func (r *wifiNetwork) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state wifiNetworkModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	_, ok, err := device.WifiNetworkID(ctx, r.sh, state.SSID.ValueString(), state.Security.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Can't read the saved Wi-Fi networks", err.Error())
		return
	}
	if !ok {
		resp.State.RemoveResource(ctx)
	}
}

// Update saves the network again with the password: only a change of password_wo_version gets
// here, since a change of name or security replaces the resource.
func (r *wifiNetwork) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan wifiNetworkModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	password := passwordOf(ctx, req.Config, plan.Security.ValueString(), &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	err := device.SaveWifiNetwork(ctx, r.sh, plan.SSID.ValueString(), plan.Security.ValueString(), password)
	if err != nil {
		resp.Diagnostics.AddError("Can't save the Wi-Fi network", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

// Delete forgets the network if the device didn't have it before. A network that it had stays.
func (r *wifiNetwork) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state wifiNetworkModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || state.PriorState.ValueString() != device.Unsaved {
		return
	}
	if err := device.ForgetWifiNetwork(ctx, r.sh, state.SSID.ValueString(), state.Security.ValueString()); err != nil {
		resp.Diagnostics.AddError("Can't forget the Wi-Fi network", err.Error())
	}
}

func needsPassword(security string) bool {
	return security == "wpa2" || security == "wpa3"
}

// passwordOf takes password_wo from the configuration, which alone holds it: the plan and the
// state never do.
func passwordOf(ctx context.Context, config tfsdk.Config, security string, diags *diag.Diagnostics) string {
	var password types.String
	diags.Append(config.GetAttribute(ctx, path.Root("password_wo"), &password)...)
	if needsPassword(security) && password.IsNull() {
		diags.AddAttributeError(path.Root("password_wo"), "The password is missing",
			"A wpa2 or wpa3 network is saved with its password: give password_wo.")
	}
	return password.ValueString()
}
