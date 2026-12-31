// Story 091: runs in <head> before the first paint (the CSP allows no inline script). Classic script, no imports.
// When the address is a post (`#/p/{id}`, `#/p/{id}/plakat`, or `?p={id}` from the "open in browser" link), the page
// starts as the post skeleton and never shows the home (header, filters, list, actions). main.js ends this state once
// the post is shown or the visitor goes to the home. If main.js never runs, a timer ends it so the home is not lost.
(function () {
  var root = document.documentElement;
  var q = /(?:^|[?&])p=([\w-]{1,64})(?:&|$)/.exec(location.search);
  var isPost = /^#\/p\/[^/?#]+(\/plakat)?$/.test(location.hash) || (!location.hash && !!q);
  if (!isPost) return;
  root.classList.add('boot-post');
  setTimeout(function () {
    root.classList.remove('boot-post');
    var s = document.getElementById('boot-skel');
    if (s) s.remove();
  }, 12000);
})();
