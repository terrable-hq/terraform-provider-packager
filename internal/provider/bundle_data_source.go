package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/terrable-hq/terraform-provider-packager/internal/bundle"
)

var _ datasource.DataSource = (*bundleDataSource)(nil)

type bundleDataSource struct{}

type bundleDataSourceModel struct {
	Name             types.String `tfsdk:"name"`
	Entrypoint       types.String `tfsdk:"entrypoint"`
	WorkingDirectory types.String `tfsdk:"working_directory"`
	OutputDirectory  types.String `tfsdk:"output_directory"`
	ArtifactPath     types.String `tfsdk:"artifact_path"`
	Base64SHA256     types.String `tfsdk:"base64sha256"`
	Size             types.Int64  `tfsdk:"size"`
	Runtime          types.String `tfsdk:"runtime"`
	Handler          types.String `tfsdk:"handler"`
}

// NewBundleDataSource returns the Lambda bundle data source.
func NewBundleDataSource() datasource.DataSource {
	return &bundleDataSource{}
}

func (d *bundleDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_bundle"
}

func (d *bundleDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Builds a Lambda ZIP from JavaScript or TypeScript with embedded esbuild, or from a Rust binary entrypoint with Cargo.",
		Attributes: map[string]schema.Attribute{
			"name": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Artifact name. The ZIP file uses this name.",
			},
			"entrypoint": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "JavaScript or TypeScript entrypoint, or a Cargo binary source (.rs) to compile for x86_64 Linux.",
			},
			"working_directory": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Directory used to resolve relative entrypoint and output paths. Defaults to the Terraform process working directory.",
			},
			"output_directory": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Directory for generated artifacts. Defaults to `.terrable/build` beneath `working_directory`.",
			},
			"artifact_path": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Absolute path to the generated Lambda ZIP artifact.",
			},
			"base64sha256": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Base64-encoded SHA-256 hash suitable for `aws_lambda_function.source_code_hash`.",
			},
			"runtime": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Suggested Lambda runtime, `nodejs24.x` for JavaScript and TypeScript or `provided.al2023` for Rust.",
			},
			"handler": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Lambda handler, `index.handler` for JavaScript and TypeScript or `bootstrap` for Rust.",
			},
			"size": schema.Int64Attribute{
				Computed:            true,
				MarkdownDescription: "Artifact size in bytes.",
			},
		},
	}
}

func (d *bundleDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var config bundleDataSourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}

	result, err := bundle.Build(ctx, bundle.Request{
		Name:             config.Name.ValueString(),
		Entrypoint:       config.Entrypoint.ValueString(),
		WorkingDirectory: optionalString(config.WorkingDirectory),
		OutputDirectory:  optionalString(config.OutputDirectory),
	})
	if err != nil {
		resp.Diagnostics.AddError("Unable to package function", err.Error())
		return
	}

	config.ArtifactPath = types.StringValue(result.ArtifactPath)
	config.Base64SHA256 = types.StringValue(result.Base64SHA256)
	config.Size = types.Int64Value(result.Size)
	config.Runtime = types.StringValue(result.Runtime)
	config.Handler = types.StringValue(result.Handler)
	resp.Diagnostics.Append(resp.State.Set(ctx, &config)...)
}

func optionalString(value types.String) string {
	if value.IsNull() || value.IsUnknown() {
		return ""
	}
	return value.ValueString()
}
