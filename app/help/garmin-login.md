# Garmin: log in again

reports logs in to Garmin Connect once and keeps the login token (valid for about a year) in a Docker
volume. Your password is not stored there. It comes from the `GARMIN_PASSWORD` secret, or from the
form if you type one in.

Garmin asks for you again when:

- **A one-time code is needed (MFA).** Open [the Garmin fix page](/fix/garmin) and tap **Send code**.
  Garmin emails you a code; enter it on the page. The page also shows where to type a password, but you
  don't need one if the stored password still works.
- **The password was rejected.** You probably changed it. Enter the new one on the fix page, which
  logs in once and keeps only the token. Then update the secret too, so a future fresh login works:
  `./set-github-secrets.sh mahn-ke/reports-by-vincent GARMIN_PASSWORD -`
- **"Too many requests".** Garmin is rate-limiting. Wait. reports only tells you if this lasts 3 days.

After a successful login, reports fetches the last 30 days right away.

While Garmin is waiting for you, the hourly sync deliberately stops trying password logins. Otherwise
it would send you an MFA email every hour, or lock the account after repeated wrong passwords.
