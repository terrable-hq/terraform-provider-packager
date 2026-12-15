package main

import (
	"context"
	"flag"
	"log"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"

	"github.com/terrable-hq/terraform-provider-packager/internal/bundle"
	packagerprovider "github.com/terrable-hq/terraform-provider-packager/internal/provider"
)

var version = "dev"

func main() {
	debug := flag.Bool("debug", false, "run the provider with debugger support")
	flag.Parse()

	session := &bundle.Session{}
	err := providerserver.Serve(
		context.Background(),
		packagerprovider.New(version, session),
		providerserver.ServeOpts{
			Address: "registry.terraform.io/terrable-hq/packager",
			Debug:   *debug,
		},
	)
	session.Close()
	if err != nil {
		log.Fatal(err)
	}
}
