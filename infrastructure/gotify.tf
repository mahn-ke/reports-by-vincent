provider "gotify" {
  endpoint = "https://notifications.by.vincent.mahn.ke"
}

# Gotify app reports sends through (re-login reminders, weigh-in check-ins).
resource "gotify_application" "reports" {
  name        = "reports"
  description = "reports.by.vincent.mahn.ke: data source logins and weigh-in check-ins"
}

# The deploy workflow turns repo secrets into env vars for docker compose (GOTIFY_TOKEN → jobs).
# On the very first apply the secret appears after this run started, so re-run the deploy once.
resource "github_actions_secret" "gotify_token" {
  repository      = "reports-by-vincent"
  secret_name     = "GOTIFY_TOKEN"
  plaintext_value = gotify_application.reports.token
}
