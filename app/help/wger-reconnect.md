# wger: reconnect

reports reads your workouts from wger (fitness.by.vincent.mahn.ke) with an OAuth token. That token
renews itself on every sync. It breaks if wger was reset, the OAuth app changed, or the token was
revoked.

Fix: open [Connect wger](/wger/connect), log in through SSO if asked, and approve. reports syncs right
away; the [calendar](/workout/calendar) shows progress.
