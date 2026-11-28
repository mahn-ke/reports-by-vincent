# A source hasn't synced for 3 days

Nothing reported a login problem, but no new data arrived. Usually a job keeps failing for another
reason, or the jobs container isn't running.

1. Look at [the fix page](/fix) for the source's last error message.
2. Open the River job UI. It's only reachable from the server:
   `ssh -L 8083:127.0.0.1:8083 hetzner2`, then open http://localhost:8083. Look at failed
   (`retryable` / `discarded`) jobs.
3. On the server, `docker compose logs --tail 200 jobs garmin` shows the errors.
4. If a container is down, re-run the deploy workflow.

For Garmin, "no new data" can also simply mean you haven't weighed yourself.
