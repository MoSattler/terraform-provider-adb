// Package provider is what OpenTofu sees: the provider and its resources.
package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/MoSattler/terraform-provider-adb/internal/device"
)

// New returns the provider at this version.
func New(version string) func() provider.Provider {
	return func() provider.Provider {
		return &adbProvider{version: version}
	}
}

type adbProvider struct {
	version string
}

type providerModel struct {
	Serial types.String `tfsdk:"serial"`
}

func (p *adbProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "adb"
	resp.Version = p.version
}

func (p *adbProvider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Configures an Android device through its ADB shell.",
		Attributes: map[string]schema.Attribute{
			"serial": schema.StringAttribute{
				Description: "The device's ADB serial. For a device on the network, its address " +
					"and port, such as 192.0.2.10:5555.",
				Required: true,
			},
		},
	}
}

// Configure connects to the device and hands it to the resources.
func (p *adbProvider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	var config providerModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if config.Serial.IsUnknown() {
		resp.Diagnostics.AddAttributeError(path.Root("serial"), "The serial is not known yet",
			"The provider reads the device for every plan, so the serial must be known when planning.")
		return
	}
	adb := device.ADB{Serial: config.Serial.ValueString()}
	if err := adb.Connect(ctx); err != nil {
		resp.Diagnostics.AddError("Can't reach the device", err.Error())
		return
	}
	resp.ResourceData = device.Device(adb)
}

func (p *adbProvider) Resources(_ context.Context) []func() resource.Resource {
	return []func() resource.Resource{newSetting, newPackage, newAPK, newWifiNetwork}
}

func (p *adbProvider) DataSources(_ context.Context) []func() datasource.DataSource {
	return nil
}

// deviceOf takes the device from what Configure handed over. Before Configure has run, it is nil.
func deviceOf(data any, diags interface{ AddError(string, string) }) device.Device {
	if data == nil {
		return nil
	}
	dev, ok := data.(device.Device)
	if !ok {
		diags.AddError("The provider is broken", "The provider handed the resource no device.")
	}
	return dev
}
