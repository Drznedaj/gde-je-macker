# ADR 0015: One owner of the browser history

Status: proposed (story 098; owner decision 1 Jan 2027). Builds on story 091 (a shared link opens on the post; the first
Back leads to where the person came from).

## Context
Only a post, its poster and the pulled-up list added a history entry. Alerts, city choice, the post form, "Pomogli smo", share
and the manage window were plain dialogs, so the phone's Back gesture left the site. Two parts (`router.js`, `sheet.js`)
listened to `popstate` on their own; a third would have made them fight.

## Decision
1. **One owner: `web/js/history.js`.** It holds the only `popstate` listener (the admin page loads it too). Everything else
   registers a *layer* (`open`) and is called back: `onPop` (Back removed it), `onForward` (bring it back without pushing; may
   refuse), `onOpen`. `router.js` and `sheet.js` no longer listen to `popstate`; `router.js` re-reads the address in
   `onSettled`, after the helper has handled each traversal.
2. **What gets an entry:** every window or step opened by a **tap**: city choice, alerts (and its pin step), the post form (and
   each of steps 2 and 3), "Pomogli smo da se pronađu", share, the manage window, a post page, the poster, the pulled-up list
   (phone), and in admin the Statistika tab. **No entry** for anything opened without a tap (a link, `?new=lost`, `?city=`,
   `#manage=`, the city picker that opens by itself on first visit): the layer has `entry: false`, so the first Back still
   leads to where the person came from. Chrome skips entries added without a tap, so none are added that way.
3. **Closing uses the same steps.** X, "Zatvori", "Nazad", Escape or a finished action close the layer, and the helper takes its
   entry with it (`history.back` or one `history.go(-n)` for a window with steps). No dead entry stays. A window closed by a
   tap is not brought back by Forward; one closed by Back is.
4. **Order:** a traversal is asynchronous, so an open or close that comes while one is in flight waits in a queue.
5. **Post form:** typed data lives in the form fields (and the existing session draft), so it survives Back and Forward.
   Forward from step 1 or 2 runs the same check as "Dalje" and is refused when a field is wrong. After publishing, the layers
   are marked dead (Forward never reopens the form or publishes) and the "published" screen vetoes the first Back (it repeats
   the existing warning `token.warn`: the manage link is shown only once); the second Back leaves, taking the form's entries
   with it.
6. **Alerts:** Back and Forward only change which view is shown. They never save, remove or switch alerts and never ask for
   a permission (only the confirm tap does).
7. **Reload:** entries carry the load's random id. After a reload the page steps below the stale window entries once, so Back
   does not need several presses. Post and poster pages are addressed by their URL and survive a reload as before.

## What is never stored
The history entry's `state` is `{ gjm: <random id of this page load>, d: <depth>, w: <count of window entries> }`. No manage
token, pin, cell, contact, label of a place, post text or photo goes into `history.state`, the address (beyond the existing
`#/p/{id}`, and the `#manage={id}` of a manage link the visitor opened) or the page title. The helper never sets the title.

## Consequences
New windows must use `trackDialog` (dialogs) or `open` (other layers) and must not call `history.pushState`, `history.back` or
listen to `popstate`. Browser tests (name them 098) follow once the browser test PR is on main.
