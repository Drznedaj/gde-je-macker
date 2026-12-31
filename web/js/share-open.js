// Story 074: loaded by the server page /p/{id} (external script, the CSP allows no inline script).
// Sends the visitor into the app at /#/p/{id}, keeping utm_source (or the source worked out from the referrer) and ?lang=.
// Without JavaScript the page keeps its normal link to the post. Classic script: the logic is in sharelink.js.
import('/js/sharelink.js').then(({ shareOpenTarget }) => {
  const to = shareOpenTarget(location.pathname, location.search, document.referrer, location.hostname);
  if (to) location.replace(to);
}).catch(() => { /* the visible link on the page still works */ });
