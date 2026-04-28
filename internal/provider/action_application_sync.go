package provider

import (
	"context"
	"fmt"
	"time"

	"github.com/argoproj-labs/terraform-provider-argocd/internal/diagnostics"
	applicationClient "github.com/argoproj/argo-cd/v3/pkg/apiclient/application"
	application "github.com/argoproj/argo-cd/v3/pkg/apis/application/v1alpha1"
	"github.com/argoproj/gitops-engine/pkg/health"
	"github.com/hashicorp/terraform-plugin-framework/action"
	actionschema "github.com/hashicorp/terraform-plugin-framework/action/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
)

const (
	syncDefaultTimeoutSecs  = int64(300)
	syncPollIntervalSeconds = 5
)

var (
	_ action.Action              = (*syncApplicationAction)(nil)
	_ action.ActionWithConfigure = (*syncApplicationAction)(nil)
)

func NewSyncApplicationAction() action.Action {
	return &syncApplicationAction{}
}

type syncApplicationAction struct {
	si *ServerInterface
}

type syncApplicationModel struct {
	AppName      types.String `tfsdk:"app_name"`
	AppNamespace types.String `tfsdk:"app_namespace"`
	Revision     types.String `tfsdk:"revision"`
	Prune        types.Bool   `tfsdk:"prune"`
	Wait         types.Bool   `tfsdk:"wait"`
	Timeout      types.Int64  `tfsdk:"timeout"`
}

func (a *syncApplicationAction) Metadata(ctx context.Context, req action.MetadataRequest, resp *action.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_application_sync"
}

func (a *syncApplicationAction) Schema(ctx context.Context, req action.SchemaRequest, resp *action.SchemaResponse) {
	resp.Schema = actionschema.Schema{
		MarkdownDescription: "Triggers a sync on an ArgoCD application and optionally waits for it to reach `Healthy`+`Synced` status.",
		Attributes: map[string]actionschema.Attribute{
			"app_name": actionschema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Name of the ArgoCD application to sync.",
			},
			"app_namespace": actionschema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Namespace of the ArgoCD application. Defaults to the ArgoCD control-plane namespace when omitted.",
			},
			"revision": actionschema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Git revision to sync to. Defaults to `HEAD` when omitted.",
			},
			"prune": actionschema.BoolAttribute{
				Optional:            true,
				MarkdownDescription: "Whether to prune resources that are no longer tracked by the application.",
			},
			"wait": actionschema.BoolAttribute{
				Optional:            true,
				MarkdownDescription: "Whether to block until the application reaches `Healthy`+`Synced` status (or `timeout` is exceeded).",
			},
			"timeout": actionschema.Int64Attribute{
				Optional:            true,
				MarkdownDescription: "Maximum number of seconds to wait when `wait = true`. Defaults to `300`.",
			},
		},
	}
}

func (a *syncApplicationAction) Configure(ctx context.Context, req action.ConfigureRequest, resp *action.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}

	si, ok := req.ProviderData.(*ServerInterface)
	if !ok {
		resp.Diagnostics.AddError(
			"Unexpected Provider Data Type",
			fmt.Sprintf("Expected *ServerInterface, got: %T. Please report this issue to the provider developers.", req.ProviderData),
		)

		return
	}

	a.si = si
}

func (a *syncApplicationAction) Invoke(ctx context.Context, req action.InvokeRequest, resp *action.InvokeResponse) {
	var config syncApplicationModel

	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)

	resp.Diagnostics.Append(a.si.InitClients(ctx)...)

	if resp.Diagnostics.HasError() {
		return
	}

	appName := config.AppName.ValueString()

	var appNamespace *string
	if !config.AppNamespace.IsNull() && !config.AppNamespace.IsUnknown() {
		ns := config.AppNamespace.ValueString()
		appNamespace = &ns
	}

	prune := !config.Prune.IsNull() && !config.Prune.IsUnknown() && config.Prune.ValueBool()

	syncReq := &applicationClient.ApplicationSyncRequest{
		Name:  &appName,
		Prune: &prune,
	}

	if appNamespace != nil {
		syncReq.AppNamespace = appNamespace
	}

	if !config.Revision.IsNull() && !config.Revision.IsUnknown() {
		rev := config.Revision.ValueString()
		syncReq.Revision = &rev
	}

	resp.SendProgress(action.InvokeProgressEvent{
		Message: fmt.Sprintf("Triggering sync for application %q", appName),
	})

	_, err := a.si.ApplicationClient.Sync(ctx, syncReq)
	if err != nil {
		resp.Diagnostics.Append(diagnostics.ArgoCDAPIError("sync", "application", appName, err)...)
		return
	}

	tflog.Trace(ctx, fmt.Sprintf("triggered sync for application %s", appName))

	wait := !config.Wait.IsNull() && !config.Wait.IsUnknown() && config.Wait.ValueBool()
	if !wait {
		return
	}

	timeoutSecs := syncDefaultTimeoutSecs
	if !config.Timeout.IsNull() && !config.Timeout.IsUnknown() {
		timeoutSecs = config.Timeout.ValueInt64()
	}

	deadline := time.Now().Add(time.Duration(timeoutSecs) * time.Second)

	for {
		if time.Now().After(deadline) {
			resp.Diagnostics.AddError(
				"Timeout waiting for application sync",
				fmt.Sprintf("Application %q did not reach Healthy+Synced status within %d seconds.", appName, timeoutSecs),
			)

			return
		}

		query := &applicationClient.ApplicationQuery{
			Name: &appName,
		}
		if appNamespace != nil {
			query.AppNamespace = appNamespace
		}

		list, err := a.si.ApplicationClient.List(ctx, query)
		if err != nil {
			resp.Diagnostics.Append(diagnostics.ArgoCDAPIError("poll", "application", appName, err)...)
			return
		}

		if len(list.Items) != 1 {
			resp.Diagnostics.AddError(
				"Unexpected application count",
				fmt.Sprintf("Expected exactly one application matching %q, got %d.", appName, len(list.Items)),
			)

			return
		}

		app := list.Items[0]

		if app.Status.Health.Status == health.HealthStatusHealthy &&
			app.Status.Sync.Status == application.SyncStatusCodeSynced {
			return
		}

		resp.SendProgress(action.InvokeProgressEvent{
			Message: fmt.Sprintf(
				"Waiting for application %q — health: %s, sync: %s",
				appName,
				app.Status.Health.Status,
				app.Status.Sync.Status,
			),
		})

		select {
		case <-ctx.Done():
			resp.Diagnostics.AddError("Context cancelled", ctx.Err().Error())
			return
		case <-time.After(syncPollIntervalSeconds * time.Second):
		}
	}
}
