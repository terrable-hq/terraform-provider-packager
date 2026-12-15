package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/terrable-hq/terraform-provider-packager/internal/bundle"
)

var _ provider.Provider = (*packagerProvider)(nil)

type packagerProvider struct {
	version string
	session *bundle.Session
}

// New returns a Terraform provider factory.
func New(version string, session *bundle.Session) func() provider.Provider {
	return func() provider.Provider {
		return &packagerProvider{version: version, session: session}
	}
}

func (p *packagerProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "packager"
	resp.Version = p.version
}

func (p *packagerProvider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{}
}

func (p *packagerProvider) Configure(_ context.Context, _ provider.ConfigureRequest, _ *provider.ConfigureResponse) {
}

func (p *packagerProvider) DataSources(_ context.Context) []func() datasource.DataSource {
	return []func() datasource.DataSource{func() datasource.DataSource { return NewBundleDataSource(p.session) }}
}

func (p *packagerProvider) Resources(_ context.Context) []func() resource.Resource {
	return nil
}
