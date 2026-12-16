// terraform-provider-adb is an OpenTofu provider that configures an Android device through its ADB
// shell.
package main

import (
	"context"
	"log"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"

	"github.com/MoSattler/terraform-provider-adb/internal/provider"
)

// version is set by the build.
var version = "dev"

func main() {
	err := providerserver.Serve(context.Background(), provider.New(version), providerserver.ServeOpts{
		Address: "registry.opentofu.org/mosattler/adb",
	})
	if err != nil {
		log.Fatal(err)
	}
}
