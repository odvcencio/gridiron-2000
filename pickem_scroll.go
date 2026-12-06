package main

// Preserve the reading position through background HTML updates. Initiated
// navigation and its hash targets still belong to GoSX.
const refreshScrollScript = `(function(){
  var positions = new WeakMap();
  var refresh = null;
  var swapObserver = new MutationObserver(function(){
    if (document.body.getAttribute("data-gosx-navigation-state") !== "pending") finishRefresh();
  });
  function capture(){
    var main = document.querySelector("main");
    var position = {x: window.scrollX, y: window.scrollY, id: "", top: 0};
    if (!main || position.y === 0) return position;
    var rect = main.getBoundingClientRect();
    var x = (Math.max(0, rect.left) + Math.min(window.innerWidth, rect.right)) / 2;
    var nodes = document.elementsFromPoint(x, Math.min(200, window.innerHeight / 3));
    for (var node of nodes) {
      var anchor = node.closest("[id]");
      if (!anchor || anchor === main || !main.contains(anchor)) continue;
      if (anchor.closest("[data-site-header], [data-site-footer]")) continue;
      var style = window.getComputedStyle ? window.getComputedStyle(anchor) : null;
      if (style && (style.position === "sticky" || style.position === "fixed")) continue;
      var top = anchor.getBoundingClientRect().top;
      if (top < -window.innerHeight) continue;
      position.id = anchor.id;
      position.top = top;
      break;
    }
    return position;
  }
  function restorePosition(position){
    var y = position.y;
    var anchor = position.id && document.getElementById(position.id);
    if (anchor && anchor.getClientRects().length) {
      y = window.scrollY + anchor.getBoundingClientRect().top - position.top;
    }
    if (Math.abs(window.scrollY - y) < 1 && Math.abs(window.scrollX - position.x) < 1) return;
    window.scrollTo({left: position.x, top: y, behavior: "instant"});
  }
  document.addEventListener("gosx:runtime:content:before", function(event){
    var target = event.detail && event.detail.target;
    if (target && target.isConnected && target.closest("main")) {
      positions.set(target, capture());
    }
  });
  function restore(event){
    var target = event.detail && event.detail.target;
    if (!target) { return; }
    var position = positions.get(target);
    positions.delete(target);
    if (position && target.isConnected) restorePosition(position);
  }
  document.addEventListener("gosx:runtime:content:after", restore);
  document.addEventListener("gosx:runtime:content:error", restore);
  function stopRefresh(){
    var previous = refresh;
    refresh = null;
    swapObserver.disconnect();
    return previous;
  }
  function finishRefresh(){
    var previous = stopRefresh();
    if (previous && previous.url === window.location.href) restorePosition(previous.position);
  }
  document.addEventListener("gosx:navigation:state", function(event){
    var detail = event.detail;
    if (!detail || !detail.state) return;
    if (detail.reason === "navigate:start") {
      stopRefresh();
      if (detail.state.pendingURL !== window.location.href) return;
      refresh = {url: window.location.href, position: capture()};
      swapObserver.observe(document.body, {attributes: true, attributeFilter: ["data-gosx-navigation-state"]});
    } else if (detail.reason === "navigate:error") {
      stopRefresh();
    }
  });
  // The request may still be in flight while the visitor scrolls. Record
  // their latest position until the incoming document starts to reconcile.
  window.addEventListener("scroll", function(){
    if (refresh && document.body.getAttribute("data-gosx-navigation-state") === "pending") {
      refresh.position = capture();
    }
  }, {passive: true});
  document.addEventListener("gosx:navigate", function(){
    if (refresh) finishRefresh();
  });
})();`
