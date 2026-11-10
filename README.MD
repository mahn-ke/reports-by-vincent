# reports.by.vincent.mahn.ke

Hosts the container serving [reports.by.vincent.mahn.ke](https://reports.by.vincent.mahn.ke).

## Container configuration

The shared deployment workflow builds `docker-bake.hcl` and publishes
`ghcr.io/mahn-ke/reports-by-vincent/{nginx,app,api,jobs,garmin}:latest` before
running Compose, which pulls them (`--pull always`). Compose never rebuilds
`build:` services on deploy, so every service with code must be a bake target.
The nginx image contains `nginx/nginx.conf`, so restarting NGINX does not require
the runner checkout. Database data remains in its named volume.
Deploy once to replace the old bind-mounted container. For local image builds,
run `docker buildx bake --file docker-bake.hcl --load`.

## Local Template Iteration

The app normally uses Go embedded templates, which are compiled into the binary and require a rebuild after HTML changes.

For local development, use the compose override file to mount templates and switch runtime loading to disk:

```sh
docker compose -f docker-compose.yml -f docker-compose.local.yml up -d app nginx
```

With this override active, edits in `app/templates/*.html` are picked up on refresh without rebuilding the app image.

## wger workouts and calendar

The `jobs` service syncs workout logs from wger ([fitness.by.vincent.mahn.ke](https://fitness.by.vincent.mahn.ke))
through wger's own OAuth2/OIDC provider. wger logs in through Keycloak, so connecting takes one click:
open `/workout/calendar` and choose **Connect wger**. The app stores the token through the API's internal
routes, and the worker refreshes it and keeps the rotated refresh token. "Resync" on the calendar page queues
a sync right away (`POST /trigger/wger` on the `jobs` service, internal network only).

The OAuth client (`reports-by-vincent`) is created by Terraform in `mahn-ke/repos`
(`infrastructure/modules/wger_oauth`). Terraform sets this repository's `WGER_OAUTH_CLIENT_ID` and
`WGER_OAUTH_CLIENT_SECRET` secrets, and fitness-by-vincent registers the client in wger on deploy.

`/workout/calendar` labels each training day Push, Pull, Legs, Full Body or Upper, trying these in order:

1. Match the day's logged exercises against the planned exercises of your wger routine days (Jaccard overlap ≥ 50%), and use that day's name. Lower counts as Legs.
2. Otherwise go by the exercises' muscles. A group with ≥ 60% of the sets decides the day. A spread over several groups is Full Body, or Upper if legs aren't among them. Rear-delt work and pullovers count as Pull.
3. Otherwise use the routine day that wger attached the session to. This comes last because wger assigns it from the schedule, not from what was trained.

The type is only a label. Overload is scored the same way as the suggestions in the wger app
([ViMaSter/wger-flutter](https://github.com/ViMaSter/wger-flutter), `lib/features/routines/progressive_overload.dart`):

- Each exercise is compared with **its own previous session**.
- The baseline is the **first N sets** of that session, where N is the number of sets planned for the exercise today (from the routine's sets config at that visit). Extra sets done last time don't raise the bar.
- A set's volume is kg × reps, or the reps for sets without weight. Overload means strictly more volume.

Each exercise counts towards each of its primary muscles in wger, or its category if wger lists none. Cardio exercises and exercises with more than four primary muscles (e.g. the rowing machine) count towards no group. A few exercises from wger.de have no muscles, or wrong ones. For those, `jobs/workers/muscle_overrides.go` holds researched primary muscles with their sources. They live in reports, not wger, because wger's weekly exercise sync from wger.de would reset local edits. A filling override is ignored as soon as wger.de tags the exercise itself; a `Replace` override corrects wrong tags and always wins. The wger app mirrors this list in `lib/features/exercises/muscle_mapping.dart`, so keep both in sync. The calf shows as two groups, "Calves (gastrocnemius)" (straight-leg raises) and "Calves (soleus)" (seated raises), because bent knees shift the work to the soleus (Signorile et al. 2002). A muscle group is overloaded when its exercises, each compared with its own last time, went up on average (the mean % change), so a hold measured in seconds × bodyweight weighs no more than a cable crunch. After a programme switch the group's volume is compared with the most similar earlier day instead. The day is:

- **green** when every group was overloaded
- **yellow** when at least half were, or when every group repeated last time exactly
- **red** when fewer than half were

**Programme switches** follow the app too. A run is a stretch of days matched to one routine. The first session of each routine day in a new run is compared per muscle group with the most similar day before the switch: among the 14 training days before the run, the one whose muscle groups overlap the most (Jaccard), the newest on a tie. Each group's volume that day (every set) is the baseline. Groups not trained on that day count as first time. Such a day shows ⇄ in the calendar and names the day it was compared with in the breakdown. Its second session is back to the per-exercise comparison.

Each calendar day shows one chip per muscle group hit: ▲ overloaded, = identical, ▼ less, or ○ first time. First-time groups don't count towards the day's colour. Clicking a day opens a breakdown styled after the app's progressive overload card. For each exercise it shows "Last time: … = volume", the session as the matching app option (More repetitions, Heavier weight, One more set, As before, or Below target), and a set-by-set table of previous set, that day's set and the difference.

## Focus (which muscle groups lag)

`/focus` ranks muscle groups by how far they lag behind the rest of your training. Each exercise's best estimated
1RM of the last 8 weeks (Epley; sets of up to 12 reps, else up to 20 marked as rough) is placed on Strength Level's
crowd-sourced standards for your bodyweight and sex (set on `/settings`): 1 Beginner, 2 Novice, 3 Intermediate, 4 Advanced,
5 Elite, linear in between. A standard scores only the prime movers of its lift (`focusStandardGroups` in
`app/focus.go`: the leg press counts for quads and glutes, not for the hamstrings and calves wger also tags). A
group's level is the median of its lifts, the overall level the median of the groups. A group half a level or more
below the overall level is a focus, a quarter level a watch. Each lift also shows the weight it would have at your
overall level ("if you bench X you should leg press Y").

Weekly sets per group (last 4 weeks, by wger's tags as in the calendar) decide the advice: below 10 sets a week more
volume (Schoenfeld 2017), otherwise train the group first in the session (Simão 2012).

A timeline at the top of `/focus` scrubs back week by week (the report as of each Sunday since the first logged set, now
at the right end): bars, colours, statuses and the focus cards update in place; the exercise tables always show today.

A lift estimated only from sets above 12 reps (marked rough) doesn't count towards a group that has estimates from sets of up to 12 reps: 1RM predictions get less accurate as the reps rise (Reynolds et al. 2006). Two-dumbbell exercises are logged as the total of both dumbbells; Strength Level counts one dumbbell, so focus halves
them (`focusTwoDumbbells`). Dips and pull-ups have reps standards (max reps at bodyweight); focus turns them into a load
with Epley, which matches the 1RMs Strength Level states, and compares the whole body moved.

**Units.** The sync keeps wger's units: repetitions, "Until Failure" and "Max Reps" count repetitions; seconds and
minutes are holds (timed sets, in seconds); lb becomes kg; distance and speed sets are skipped. Holds count as sets but
get no e1RM and stay out of volume load; the calendar compares them in kg·s (seconds × load). wger's **Body Weight**
weight unit marks a bodyweight exercise (e.g. the plank): the logged weight is added on top of bodyweight, and reports
uses bodyweight that day plus it, so the same 60 s plank after a bulk counts as more.

**Assisted exercises** (assisted dip and pull-up machines) are logged with the machine setting, the weight that helps.
Every page (calendar, body, checkpoints, insights, focus) uses bodyweight that day (latest weigh-in on or before it)
minus that setting instead: 20 kg of assistance at 90 kg is a set at 70 kg (`app/assisted.go`). Which exercises are
assisted is set on `/settings` (default: Dips and Pull-ups). Checkpoints are frozen, so regenerate them after changing it.

The standards are in `app/focus_standards.go`, copied from the "By Bodyweight" tables at
`https://strengthlevel.com/strength-standards/<slug>/kg` (2026-12-04). `focusExerciseStandards` maps wger exercise ids
to them; exercises without a fitting standard (high-incline smith press, cable press-arounds, ...) only count towards
sets and are listed as unscored.

## MyFitnessPal nutrition

The `jobs` service pulls calories, carbs, fat and protein per day from MyFitnessPal's nutrition reports (last 90 days)
once a day, and `/nutrition` shows them. A day is only overwritten when its new calorie total is higher.

MFP has no API token. The worker uses the website's NextAuth session cookie (`__Secure-next-auth.session-token`),
which expires after 30 days. Each run calls `/api/auth/session`, which re-issues the cookie with a fresh expiry, and
stores it in `mfp_session`. Later runs use the stored cookie, so the daily sync keeps the session alive.
`MFP_COOKIE` only seeds it: when the secret changes (compared by SHA-256), its value replaces the stored session.

`/nutrition` shows the last successful sync and, when the sync fails, why. "Resync" queues a sync right away
(`POST /trigger/myfitnesspal` on the `jobs` service). If it reports **session expired** (e.g. after a logout on
myfitnesspal.com or more than 30 days without a successful run), a notification links to `/fix/myfitnesspal`. There
you can paste a new cookie (stored as a `manual` session, no redeploy), or import the last 90 days from your phone
with a `javascript:` snippet that runs on myfitnesspal.com (see `/help/myfitnesspal-session`). An expired session
cancels the job instead of retrying it.

## Notifications, fix pages and help

`jobs` sends push notifications through Gotify (notifications.by.vincent.mahn.ke, app **reports**, created by
`infrastructure/gotify.tf`, which also writes the `GOTIFY_TOKEN` repo secret; re-run the first deploy once so the secret
reaches compose). Without `GOTIFY_TOKEN` notifications are off.

Every sync records its outcome in `source_status` (`jobs/workers/health.go`):

| Outcome | State | Notification |
|---|---|---|
| Session expired, MFA needed, login rejected, reconnect needed | `needs_action` | Right away, then at most daily, linking to `/fix/<source>` |
| Rate limited / other errors | `error` | Only after 3 days |
| No success for 3 days without an error (hourly check) | `error` / `stale` | Once a day |
| Success after a notified problem | `ok` | Quiet "syncing again" |

Fix flows: Garmin logs in through the sidecar (`POST /login`, MFA code supported; the garth token is kept in the
`garmin_tokens` volume, the password never is), MFP takes a pasted cookie or a phone snippet, wger reconnects through
`/wger/connect`, FitX needs the `FITX_PASSWORD` secret updated. While Garmin waits for the user, the background poll stops
trying password logins (no hourly MFA mails, no lockouts). Guides live in `app/help/*.md` and are served at `/help`.

Logging in through SSO returns to the page you asked for, so notification links survive an expired session.

## Weight vs. training (body page)

`/body` has a weekly chart of bodyweight against training: weight (median weigh-in of the week), a strength
index and logged sets as bars (cardio and whole-body machines excluded). The strength index is the median, over
exercises logged in 3+ weeks, of each exercise's best Epley e1RM that week (sets of ≤ 12 reps), as % of that
exercise's own median. "Strength per kg" divides it by bodyweight. A verdict above the chart reads the
slopes of the last 8 weeks (`app/progress.go`).

Total volume load (kg × reps) is only in the tooltip. It is a poor proxy for muscle growth: it rises when you add
sets or reps, and the hypertrophy dose-response research counts hard sets per muscle instead (Schoenfeld,
Ogborn & Krieger 2017). Strength holding or rising while weight drops means fat loss with muscle most likely kept,
not proof of growth: an energy deficit blunts lean-mass gains but not strength gains (Murphy & Koehler 2022), and
strength and size can change separately (Loenneke et al. 2019).

## Checkpoints

`/checkpoints` freezes 4-week snapshots of weight, training and nutrition (`app/checkpoints.go`, stored in the
`checkpoints` table). A checkpoint is taken at the first full window, when the weekly weight comes back within 0.5 kg
of a checkpoint 8+ weeks older (**revisit**), when it moved 2+ kg since the last one, or 6 weeks after the last one,
with at least 3 weeks in between. The running week is never frozen.

Each checkpoint is compared with the newest earlier one at about the same weight (±1 kg, windows not overlapping),
else with the previous one: "When you were around 82 kg you did …". Indicators: strength (median change of each
exercise's best e1RM over the exercises in both windows), strength per kg, volume load per kg bodyweight, hard sets
and sessions per week, protein (g/kg), calories (context) and, at the same weight, scale body fat. They feed "keep
doing" and "look at" lists; the detail page also lists top lift changes, sets per muscle group, and lets you pick
any earlier checkpoint to compare with. The dashboard shows the latest one.

Loading the page (or the dashboard) inserts checkpoints that the data yields but the table lacks, so past
checkpoints appear retroactively. Existing rows are never overwritten; **Regenerate** deletes all and rebuilds them
(after a backfill or a rule change).

## Weigh-in check-in and insights

The `/body` chart defaults to a linear time axis with weekly grid intervals, so gaps between measurements
remain visible and more frequent measurements keep their actual dates. Switch **X axis** to **One by one**
to space measurements evenly. The chart connects recorded measurements; it does not invent missing values.

Garmin is polled hourly (`GARMIN_INTERVAL`, last 14 days) plus a daily full run. The first new weigh-in of a local day
(`TZ`, under 36 h old) creates a check-in and sends "⚖️ Weigh-in logged" linking to `/checkin/<id>`: fatigue, sleep,
soreness, stress, hunger (1–5) and an optional waist measurement. `/checkin/latest` (linked from Insights) opens the
newest check-in without the notification, e.g. to add or correct the waist; submitting again updates the answers.

Submitting it runs the recommendation engine (`app/recommend`, pure Go, table-tested) and stores a snapshot in
`recommendation_runs`; `/insights/<id>` shows it. The engine combines the weight trend (EWMA, %/week), the strength
trend (e1RM index from wger sets), waist, and BIA body fat (tie-breaker only). From these it suggests at most two changes,
one per lever, across data, recovery, phase (deficit → diet break → maintenance), energy, macros and training. An
accepted change ("I did this") holds its lever for 14 days. Accepting a phase suggestion records the phase in `phases`.
The full catalogue is at `/help/recommendations`, the papers at `/help/references`. Your sex (`male`/`female`,
set on `/settings`, else the `PROFILE_SEX` environment variable) enables body-fat-based target rates; unset means a flat
~0.5 %/week. `/settings` also shows the bodyweight the focus page uses.

Tests: `go test ./...` in `app`, `api` and `jobs`; the Garmin sidecar has `python -m unittest garmin/test_main.py`
(needs Flask).

## PostgreSQL 18 upgrade

PostgreSQL 18 cannot open the PostgreSQL 17 data directory, and its image
expects a single mount at `/var/lib/postgresql`. The database therefore moves
to the new `postgres18_data` volume. On the Docker host, run
`.\scripts\Upgrade-Postgres18.ps1` from the checkout directly before deploying
the `postgres:18` configuration. It stops the database and its writers, dumps
PostgreSQL 17, restores into `reports_postgres18_data`, and verifies row counts.
The old `reports_postgres_data` volume is left unchanged for rollback.
