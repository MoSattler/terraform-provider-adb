// Package provider is what OpenTofu sees of Androidix: the provider and its resources.
package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/MoSattler/androidix/internal/device"
)

// New returns the provider at this version.
func New(version string) func() provider.Provider {
	return func() provider.Provider {
		return &androidix{version: version}
	}
}

type androidix struct {
	version string
}

type providerModel struct {
	Serial types.String `tfsdk:"serial"`
}

func (p *androidix) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "androidix"
	resp.Version = p.version
}

func (p *androidix) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Configures an Android device through its ADB shell.",
		Attributes: map[string]schema.Attribute{
			"serial": schema.StringAttribute{
				Description: "The device's ADB serial. For a device on the network, its address " +
					"and port, such as 192.168.1.120:5555.",
				Required: true,
			},
		},
	}
}

// Configure connects to the device and hands its shell to the resources.
func (p *androidix) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	var config providerModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if config.Serial.IsUnknown() {
		resp.Diagnostics.AddAttributeError(path.Root("serial"), "The serial is not known yet",
			"Androidix reads the device for every plan, so the serial must be known when planning.")
		return
	}
	adb := device.ADB{Serial: config.Serial.ValueString()}
	if err := adb.Connect(ctx); err != nil {
		resp.Diagnostics.AddError("Can't reach the device", err.Error())
		return
	}
	resp.ResourceData = device.Shell(adb)
}

func (p *androidix) Resources(_ context.Context) []func() resource.Resource {
	return []func() resource.Resource{newSetting, newPackage}
}

func (p *androidix) DataSources(_ context.Context) []func() datasource.DataSource {
	return nil
}

// shellOf takes the device's shell from what Configure handed over. Before Configure has run, it
// is nil.
func shellOf(data any, diags interface{ AddError(string, string) }) device.Shell {
	if data == nil {
		return nil
	}
	sh, ok := data.(device.Shell)
	if !ok {
		diags.AddError("Androidix is broken", "The provider handed the resource no device shell.")
	}
	return sh
}
