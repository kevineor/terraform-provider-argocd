package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestAccArgocdApplicationSyncAction(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				// Create an application then invoke sync without waiting.
				Config: `
resource "argocd_application" "sync_test" {
  metadata {
    name      = "sync-action-test"
    namespace = "argocd"
  }
  spec {
    destination {
      server    = "https://kubernetes.default.svc"
      namespace = "default"
    }
    source {
      repo_url        = "https://github.com/argoproj/argocd-example-apps"
      path            = "guestbook"
      target_revision = "HEAD"
    }
    project = "default"
  }
}

action "argocd_application_sync" "sync_test" {
  config {
    app_name = argocd_application.sync_test.metadata[0].name
    prune    = false
    wait     = false
  }
}
`,
			},
		},
	})
}

func TestAccArgocdApplicationSyncAction_withWait(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: `
resource "argocd_application" "sync_wait_test" {
  metadata {
    name      = "sync-action-wait-test"
    namespace = "argocd"
  }
  spec {
    destination {
      server    = "https://kubernetes.default.svc"
      namespace = "default"
    }
    source {
      repo_url        = "https://github.com/argoproj/argocd-example-apps"
      path            = "guestbook"
      target_revision = "HEAD"
    }
    project = "default"
  }
}

action "argocd_application_sync" "sync_wait_test" {
  config {
    app_name = argocd_application.sync_wait_test.metadata[0].name
    revision = "HEAD"
    prune    = true
    wait     = true
    timeout  = 300
  }
}
`,
			},
		},
	})
}
