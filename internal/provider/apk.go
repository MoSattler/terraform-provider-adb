package provider

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/MoSattler/terraform-provider-adb/internal/device"
)

var (
	httpURL   = regexp.MustCompile(`^https?://\S+$`)
	sha256Hex = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// apk is the resource adb_apk: an app installed from an APK file, which the provider downloads and
// checks. It keeps whether the device had the app before, and uninstalls only an app it lacked.
type apk struct {
	dev device.Device
}

type apkModel struct {
	Package    types.String `tfsdk:"package"`
	URL        types.String `tfsdk:"url"`
	SHA256     types.String `tfsdk:"sha256"`
	PriorState types.String `tfsdk:"prior_state"`
}

func newAPK() resource.Resource {
	return &apk{}
}

func (r *apk) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_apk"
}

func (r *apk) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "An app installed from an APK file, which the provider downloads and installs only " +
			"if its SHA-256 is the declared one. A new app goes to user 0, the device's owner, and " +
			"adb_package gives it to others. An update leaves each user's state of the app as it was.",
		Attributes: map[string]schema.Attribute{
			"package": schema.StringAttribute{
				Description:   "The app's package name, such as com.tailscale.ipn.",
				Required:      true,
				Validators:    []validator.String{stringvalidator.RegexMatches(device.PackageName, "must be an Android package name")},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"url": schema.StringAttribute{
				Description: "Where the APK is downloaded from: one APK file, such as a universal one.",
				Required:    true,
				Validators:  []validator.String{stringvalidator.RegexMatches(httpURL, "must be an http or https URL")},
			},
			"sha256": schema.StringAttribute{
				Description: "The APK's SHA-256, in lowercase hex. The provider installs only the file that " +
					"has it, and a plan shows an APK on the device that differs, such as one that an app " +
					"store updated.",
				Required:   true,
				Validators: []validator.String{stringvalidator.RegexMatches(sha256Hex, "must be a SHA-256 in lowercase hex")},
			},
			"prior_state": schema.StringAttribute{
				Description: "Whether the device had the app before this resource installed it: installed " +
					"or uninstalled. Removing the resource uninstalls an app that the device didn't have, " +
					"with its data, and leaves one that it had, at the version installed here.",
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
		},
	}
}

func (r *apk) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.dev = deviceOf(req.ProviderData, &resp.Diagnostics)
}

func (r *apk) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan apkModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	have, err := device.APK(ctx, r.dev, plan.Package.ValueString())
	prior := device.Installed
	switch {
	case errors.Is(err, device.ErrNotOnDevice):
		prior = device.Uninstalled
	case err != nil:
		resp.Diagnostics.AddError("Can't read the app's APK", err.Error())
		return
	}
	plan.PriorState = types.StringValue(prior)
	// Saved only after the install: putting back "uninstalled" deletes the app with its data, which
	// is right only once this resource has installed it.
	if have != plan.SHA256.ValueString() {
		if r.install(ctx, plan, &resp.Diagnostics); resp.Diagnostics.HasError() {
			return
		}
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

// Read takes the SHA-256 of the APK that the device holds, so a plan shows an APK that differs. An
// app that has left the device has nothing to uninstall, so the resource goes with it.
func (r *apk) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state apkModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	have, err := device.APK(ctx, r.dev, state.Package.ValueString())
	if errors.Is(err, device.ErrNotOnDevice) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Can't read the app's APK", err.Error())
		return
	}
	state.SHA256 = types.StringValue(have)
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

// Update installs the declared APK, unless the device holds it already: a change of url alone
// needs no install, and a change of package replaces the resource.
func (r *apk) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan apkModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	have, err := device.APK(ctx, r.dev, plan.Package.ValueString())
	if err != nil && !errors.Is(err, device.ErrNotOnDevice) {
		resp.Diagnostics.AddError("Can't read the app's APK", err.Error())
		return
	}
	if have != plan.SHA256.ValueString() {
		if r.install(ctx, plan, &resp.Diagnostics); resp.Diagnostics.HasError() {
			return
		}
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

// Delete uninstalls the app if the device didn't have it before. An app that it had stays.
func (r *apk) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state apkModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || state.PriorState.ValueString() != device.Uninstalled {
		return
	}
	err := device.RemoveApp(ctx, r.dev, state.Package.ValueString())
	if err != nil && !errors.Is(err, device.ErrNotOnDevice) {
		resp.Diagnostics.AddError("Can't uninstall the app", err.Error())
	}
}

// install downloads the declared APK, checks it and installs it.
func (r *apk) install(ctx context.Context, plan apkModel, diags *diag.Diagnostics) {
	file, err := fetch(ctx, plan.URL.ValueString(), plan.SHA256.ValueString())
	if err != nil {
		diags.AddError("Can't download the APK", err.Error())
		return
	}
	defer os.Remove(file)
	if err := device.InstallAPK(ctx, r.dev, plan.Package.ValueString(), file, plan.SHA256.ValueString()); err != nil {
		diags.AddError("Can't install the APK", err.Error())
	}
}

// fetch downloads the file at url into a temporary file, and checks that its SHA-256 is want. The
// caller removes the file.
func fetch(ctx context.Context, url, want string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%s: %s", url, resp.Status)
	}
	f, err := os.CreateTemp("", "adb-*.apk")
	if err != nil {
		return "", err
	}
	sum := sha256.New()
	_, err = io.Copy(io.MultiWriter(f, sum), resp.Body)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if got := hex.EncodeToString(sum.Sum(nil)); err == nil && got != want {
		err = fmt.Errorf("the file at %s has the SHA-256 %s, not %s", url, got, want)
	}
	if err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}
