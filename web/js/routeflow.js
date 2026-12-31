// Story 091: what happens when the route changes (post page open / close / poster). No DOM here: main.js gives the
// pieces in `d`, so it can be tested without a browser. The flow never waits for the map: the post is asked for at once;
// moving the map to the post is done when both the post and the map are ready, whichever comes last.
//
// d: { postPage: {open(id), hide()}, poster: {open(id), hide()}, getMap(), mapReady(),
//      onEnter(id), onLeave(), onOpening(), onShown(post), onPosterClosed?(), bootDone() }
export function createRouteFlow(d) {
  let seq = 0; // bumped on every route change; async work from an older route must not show the page
  let open = false;
  let shownId = null; // id of the post page currently painted (the poster sits on top of it)
  let pending = null; // post to bring the map to once the map is ready

  // Deep link to a post outside the current view: bring the map to it.
  function focusMap(p) {
    const map = d.getMap();
    if (!map || !d.mapReady()) { pending = p; return; }
    pending = null;
    const { lon, lat } = p.last_seen_point;
    if (!map.getBounds().contains([lon, lat])) map.jumpTo({ center: [lon, lat], zoom: 15 });
  }

  async function onRoute(r) {
    const mine = ++seq;
    if (!r) {
      d.bootDone();
      pending = null;
      if (!open) return;
      open = false;
      shownId = null;
      d.poster.hide();
      d.postPage.hide();
      d.onLeave();
      return;
    }
    if (!open) { open = true; d.onEnter(r.id); }
    if (shownId === r.id) { // poster <-> post page of the same post: keep the page, just toggle the poster
      if (r.poster) await d.poster.open(r.id);
      else { d.poster.hide(); d.onPosterClosed?.(); }
      return;
    }
    d.poster.hide();
    const opening = d.postPage.open(r.id); // paints the skeleton at once, then the post when it arrives
    d.onOpening();
    const p = await opening;
    d.bootDone();
    if (mine !== seq || !open) return;
    shownId = p ? r.id : null;
    if (p) d.onShown(p);
    if (r.poster && p) await d.poster.open(r.id);
    if (p && mine === seq && open) focusMap(p);
  }

  return {
    onRoute,
    isOpen: () => open,
    /** The map finished loading: apply a pending "show the post" only if its page is still open. */
    mapLoaded() {
      if (open && pending) focusMap(pending);
      else pending = null;
    },
  };
}
