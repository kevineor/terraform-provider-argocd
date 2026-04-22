# Standalone sync — triggered via `terraform apply`
action "argocd_application_sync" "my_app" {
  config {
    app_name = argocd_application.my_app.metadata[0].name
    revision = "HEAD"
    prune    = true
    wait     = true
    timeout  = 300
  }
}
