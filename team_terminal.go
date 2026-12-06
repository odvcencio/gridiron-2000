package main

// Hold roster fragment updates while editing controls are in use. Team
// disclosures and scroll position survive refreshes for the same team and week.
const teamTerminalScript = `(function(){
  var pending = new Map(), snapshots = new WeakMap(), drafts = new WeakSet();
  var rosterRegions = ".team-lineup-sync, #players-pool-region, #waivers[data-gosx-region], #trades-live-region, #activity-feed-region, #locker-board-region, .wire-feed[data-gosx-region], .admin-attention-region[data-gosx-region], .commissioner-hq__fleet-region[data-gosx-region]";
  var pointer = null;
  function isTeam(target){
    return target && target.classList && target.classList.contains("team-lineup-sync");
  }
  function isRosterRegion(target){
    return target && target.matches && target.matches(rosterRegions);
  }
  function context(target){
    if (!isTeam(target)) { return target.getAttribute("data-gosx-region-url"); }
    var root = target.querySelector(".team-lineup-region");
    return root && root.getAttribute("data-gosx-transfer-context");
  }
  function editing(target){
    if (pointer && target.contains(pointer)) { return true; }
    var active = document.activeElement;
    if (active && target.contains(active) && active.matches("input, select, textarea, button")) { return true; }
    if (target.querySelector(".lineup-move-disclosure[open], .action-confirmation[open], .pool-filter-disclosure[open], .stat-tip[open], .pool-legend[open], .trade-counter-details[open], .wire-more[open], .commissioner-hq__draft-night[open], .commissioner-hq__build[open]")) { return true; }
    return Array.from(target.querySelectorAll("form")).some(function(form){ return drafts.has(form); });
  }
  function install(){
    var dom = window.__gosx && window.__gosx.host && window.__gosx.host.dom;
    if (!dom || typeof dom.replace !== "function" || dom.replace.gridironTeam) { return; }
    var replace = dom.replace;
    dom.replace = function(target, html){
      if (isRosterRegion(target) && target.isConnected && editing(target)) {
        pending.set(target, {html: html, context: context(target)});
        return true;
      }
      pending.delete(target);
      return replace.apply(this, arguments);
    };
    dom.replace.gridironTeam = true;
  }
  function flush(){
    pending.forEach(function(update, target){
      if (!target.isConnected || context(target) !== update.context) { pending.delete(target); return; }
      if (editing(target)) { return; }
      pending.delete(target);
      window.__gosx.host.dom.replace(target, update.html);
    });
  }
  document.addEventListener("gosx:region:before", function(event){
    if (isRosterRegion(event.detail && event.detail.element)) { install(); }
  });
  document.addEventListener("pointerdown", function(event){ pointer = event.target; }, true);
  document.addEventListener("pointerup", function(){ pointer = null; flush(); }, true);
  document.addEventListener("pointercancel", function(){ pointer = null; flush(); }, true);
  document.addEventListener("focusout", function(){ queueMicrotask(flush); });
  document.addEventListener("toggle", flush, true);
  document.addEventListener("change", function(event){
    var form = event.target && event.target.closest && event.target.closest("form");
    if (form && form.matches && form.matches("form.pool-search-bar")) { return; }
    if (form && form.closest(rosterRegions) && !form.closest("details")) { drafts.add(form); }
  });
  document.addEventListener("submit", function(event){
    var form = event.target;
    var region = form && form.closest && form.closest(rosterRegions);
    if (region) { drafts.delete(form); pending.delete(region); }
  }, true);
  document.addEventListener("reset", function(event){
    drafts.delete(event.target);
    queueMicrotask(flush);
  });
  document.addEventListener("gosx:runtime:content:before", function(event){
    var target = event.detail && event.detail.target;
    if (target && !isRosterRegion(target) && target.querySelector && target.querySelector(rosterRegions)) { pending.clear(); }
    if (!isTeam(target) || !target.isConnected) { return; }
    var open = new Map();
    target.querySelectorAll("details[data-team-disclosure]").forEach(function(details){
      open.set(details.getAttribute("data-team-disclosure"), details.open);
    });
    var active = document.activeElement;
    var focus = active && target.contains(active) && active.matches("summary")
      ? active.parentElement.getAttribute("data-team-disclosure") : null;
    snapshots.set(target, {context: context(target), open: open, focus: focus});
  });
  function restore(event){
    var target = event.detail && event.detail.target;
    if (!target) { return; }
    var snapshot = snapshots.get(target);
    snapshots.delete(target);
    if (!snapshot || !target.isConnected || snapshot.context !== context(target)) { return; }
    target.querySelectorAll("details[data-team-disclosure]").forEach(function(details){
      var key = details.getAttribute("data-team-disclosure");
      if (snapshot.open.has(key)) { details.open = snapshot.open.get(key); }
      if (snapshot.focus && key === snapshot.focus) { details.querySelector("summary").focus({preventScroll: true}); }
    });
  }
  document.addEventListener("gosx:runtime:content:after", restore);
  document.addEventListener("gosx:runtime:content:error", restore);
})();`
