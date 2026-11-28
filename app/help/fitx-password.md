# FitX: login rejected

reports logs in to mein.fitx.de with the `FITX_EMAIL` / `FITX_PASSWORD` secrets. If FitX rejects them,
you probably changed your FitX password.

1. On your computer, in the `mahn-ke` folder, run:
   `./set-github-secrets.sh mahn-ke/reports-by-vincent FITX_PASSWORD -`
   It asks for the new password without echoing it.
2. Re-run the **deploy** workflow of `mahn-ke/reports-by-vincent` on GitHub. Secrets only reach the
   containers on deploy.

FitX has no MFA, so there is nothing to do in the browser.
