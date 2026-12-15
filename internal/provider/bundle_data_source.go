package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/terrable-hq/terraform-provider-packager/internal/bundle"
)

var _ datasource.DataSourceWithValidateConfig = (*bundleDataSource)(nil)

type bundleDataSource struct{ session *bundle.Session }

type bundleDataSourceModel struct {
	Include          types.Set    `tfsdk:"include"`
	TargetRuntime    types.String `tfsdk:"target_runtime"`
	Name             types.String `tfsdk:"name"`
	Handler          types.String `tfsdk:"handler"`
	ResolvedHandler  types.String `tfsdk:"resolved_handler"`
	WorkingDirectory types.String `tfsdk:"working_directory"`
	OutputDirectory  types.String `tfsdk:"output_directory"`
	ArtifactPath     types.String `tfsdk:"artifact_path"`
	Base64SHA256     types.String `tfsdk:"base64sha256"`
	Size             types.Int64  `tfsdk:"size"`
}

// NewBundleDataSource returns the Lambda bundle data source.
func NewBundleDataSource(session *bundle.Session) datasource.DataSource {
	return &bundleDataSource{session: session}
}

func (d *bundleDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_bundle"
}

func (d *bundleDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Builds a content-addressed ZIP for the requested Lambda runtime.",
		Attributes: map[string]schema.Attribute{
			"name": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Artifact name. The ZIP file uses this name.",
			},
			"handler": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Source or project path for `target_runtime`, optionally followed by ` >> ` and the complete Lambda handler name.",
			},
			"include":        schema.SetAttribute{Optional: true, ElementType: types.StringType, MarkdownDescription: "Explicit local files, relative to the handler directory. Only supported for script handlers that allow includes."},
			"target_runtime": schema.StringAttribute{Required: true, MarkdownDescription: "AWS Lambda runtime identifier. Use the same value as aws_lambda_function.runtime."},
			"working_directory": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Directory used to resolve relative handler and output paths. Defaults to the Terraform process working directory.",
			},
			"output_directory": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Directory for generated artifacts. Defaults to `.terrable/build` beneath `working_directory`.",
			},
			"resolved_handler": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Handler name for `aws_lambda_function.handler`. Uses the runtime default unless overridden.",
			},
			"artifact_path": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Absolute path to the generated Lambda ZIP artifact.",
			},
			"base64sha256": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Base64-encoded SHA-256 hash suitable for `aws_lambda_function.source_code_hash`.",
			},
			"size": schema.Int64Attribute{
				Computed:            true,
				MarkdownDescription: "Artifact size in bytes.",
			},
		},
	}
}

func (d *bundleDataSource) ValidateConfig(ctx context.Context, req datasource.ValidateConfigRequest, resp *datasource.ValidateConfigResponse) {
	var config bundleDataSourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() || config.Handler.IsUnknown() || config.Handler.IsNull() ||
		config.TargetRuntime.IsUnknown() || config.TargetRuntime.IsNull() {
		return
	}
	if err := bundle.ValidateHandler(config.TargetRuntime.ValueString(), config.Handler.ValueString()); err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("handler"), "Invalid Lambda handler", err.Error())
	}
}

func (d *bundleDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var config bundleDataSourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}

	var include []string
	if !config.Include.IsNull() {
		resp.Diagnostics.Append(config.Include.ElementsAs(ctx, &include, false)...)
		if resp.Diagnostics.HasError() {
			return
		}
	}
	result, err := bundle.Build(ctx, bundle.Request{
		Include:          include,
		Session:          d.session,
		Name:             config.Name.ValueString(),
		TargetRuntime:    config.TargetRuntime.ValueString(),
		Entrypoint:       config.Handler.ValueString(),
		WorkingDirectory: optionalString(config.WorkingDirectory),
		OutputDirectory:  optionalString(config.OutputDirectory),
	})
	if err != nil {
		resp.Diagnostics.AddError("Unable to package function", err.Error())
		return
	}

	config.ResolvedHandler = types.StringValue(result.ResolvedHandler)
	config.ArtifactPath = types.StringValue(result.ArtifactPath)
	config.Base64SHA256 = types.StringValue(result.Base64SHA256)
	config.Size = types.Int64Value(result.Size)
	resp.Diagnostics.Append(resp.State.Set(ctx, &config)...)
}

func optionalString(value types.String) string {
	if value.IsNull() || value.IsUnknown() {
		return ""
	}
	return value.ValueString()
}
