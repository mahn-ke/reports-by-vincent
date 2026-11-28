# MyFitnessPal: restore the session

reports reads your nutrition through your MyFitnessPal login session. The session lasts 30 days and is
renewed on every daily sync. It only breaks if a sync could not run for a while, or if you logged out
of MyFitnessPal everywhere.

You have two ways to fix it. Both start on [the MyFitnessPal fix page](/fix/myfitnesspal).

## Option A: on your phone (snippet)

This imports the last 90 days right away. It does not repair the daily sync; use option B for that
when you're at a computer. Until then, the reminder comes back once a day.

**Android, Chrome**

1. Open [www.myfitnesspal.com](https://www.myfitnesspal.com) in Chrome and log in.
2. On the fix page, tap **Copy snippet**.
3. Switch back to the MyFitnessPal tab and tap the address bar.
4. Type `javascript:` yourself, then paste. Chrome removes `javascript:` from pasted text, so you have
   to type that part.
5. Pick the entry that shows the typed address, not a search suggestion.
6. The page switches to reports and shows how many days it found. Tap **Import**.

**iPhone, Safari**

Safari won't run `javascript:` typed into the address bar, but it does run it from a bookmark:

1. Bookmark any page, then edit that bookmark. Name it "reports import" and replace its address with
   `javascript:` followed by the copied snippet.
2. Open www.myfitnesspal.com (logged in) and tap the bookmark.

Firefox for Android blocks `javascript:` addresses; use Chrome.

If the snippet shows "HTTP 401", you're not logged in to MyFitnessPal in that browser.

## Option B: at a computer (paste the cookie)

This repairs the daily sync.

1. Log in at [www.myfitnesspal.com](https://www.myfitnesspal.com) in a desktop browser.
2. Open DevTools (F12) and go to **Application** (Chrome) or **Storage** (Firefox), then **Cookies** →
   `https://www.myfitnesspal.com`.
3. Copy the **value** of `__Secure-next-auth.session-token`.
4. Paste it into the form on the fix page and save. reports starts a sync right away.

The cookie is a login credential. Paste it only into reports and don't send it anywhere else. reports
stores it in its own database and nowhere else.

Once you save a cookie on the fix page, you no longer need to update the `MFP_COOKIE` GitHub secret.
The secret only seeds the very first session. A new value for it replaces whatever is stored.
