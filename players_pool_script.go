package main

// Progressive enhancement for /players: debounced live search, in-place filter
// clicks, and smart pagination that swap #players-pool-results without
// detaching #players-search or jumping the viewport back to the top. Native
// GET form submit and links continue to work identically without JavaScript.
const playersPoolScript = `(function(){
  var timer = null;
  var activeController = null;
  var requestSeq = 0;
  var rebindTimer = null;
  var pendingRebinds = [];

  function poolRegion(){
    return document.getElementById("players-pool-region");
  }

  function flushRebinds(){
    if (rebindTimer) {
      clearTimeout(rebindTimer);
      rebindTimer = null;
    }
    var list = pendingRebinds;
    pendingRebinds = [];
    var regions = window.__gosx && window.__gosx.regions;
    if (!regions || typeof regions.mount !== "function") return;
    for (var i = 0; i < list.length; i++) {
      var el = list[i];
      if (el && el.isConnected) regions.mount(el);
    }
  }

  function buildFragmentURL(kind, search){
    var params = new URLSearchParams(search || "");
    var out = new URLSearchParams();
    var pos = params.get("pos");
    if (pos) out.set("pos", pos);
    var q = params.get("q");
    if (q) out.set("q", q);
    var page = parseInt(params.get("page") || "", 10);
    if (page > 1) out.set("page", String(page));
    var avail = params.get("avail");
    if (avail) out.set("avail", avail);
    var sort = params.get("sort");
    if (sort) out.set("sort", sort);
    var qs = out.toString();
    return "/players/fragment/" + kind + (qs ? "?" + qs : "");
  }

  function buildSearchPageURL(form){
    var data = new FormData(form);
    var out = new URLSearchParams();
    var pos = String(data.get("pos") || "").trim();
    var q = String(data.get("q") || "").trim();
    var avail = String(data.get("avail") || "").trim();
    var sort = String(data.get("sort") || "").trim();
    if (pos) out.set("pos", pos);
    if (q) out.set("q", q);
    if (avail) out.set("avail", avail);
    if (sort && sort.toLowerCase() === "rank") out.set("sort", "rank");
    var qs = out.toString();
    return "/players" + (qs ? "?" + qs : "");
  }

  function syncClearButton(form, incomingForm){
    if (!form || !incomingForm) return;
    var existing = form.querySelector(".pool-search-clear");
    var incoming = incomingForm.querySelector(".pool-search-clear");
    if (incoming) {
      if (existing) {
        existing.setAttribute("href", incoming.getAttribute("href") || "/players");
      } else {
        var submit = form.querySelector('button[type="submit"]');
        var clone = document.importNode(incoming, true);
        if (submit) form.insertBefore(clone, submit);
        else form.appendChild(clone);
      }
    } else if (existing) {
      existing.remove();
    }
  }

  function syncHiddenInputs(form, incomingForm){
    if (!form || !incomingForm) return;
    var names = ["pos", "avail", "sort"];
    for (var i = 0; i < names.length; i++) {
      var name = names[i];
      var incoming = incomingForm.querySelector('input[type="hidden"][name="' + name + '"]');
      var existing = form.querySelector('input[type="hidden"][name="' + name + '"]');
      if (incoming) {
        if (existing) {
          existing.value = incoming.value;
        } else {
          form.appendChild(document.importNode(incoming, true));
        }
      } else if (existing) {
        existing.remove();
      }
    }
  }

  function syncFilters(region, doc, closeDisclosure){
    var current = region.querySelector(".pool-filter-disclosure");
    var incoming = doc.querySelector(".pool-filter-disclosure");
    if (!current || !incoming) return;
    var wasOpen = current.hasAttribute("open");
    current.innerHTML = incoming.innerHTML;
    if (wasOpen && !closeDisclosure) {
      current.setAttribute("open", "");
    } else if (closeDisclosure) {
      current.removeAttribute("open");
    }
  }

  function scrollToResultsTopIfPast(){
    var results = document.getElementById("players-pool-results");
    if (!results) return;
    var rail = document.getElementById("pool-search");
    var headerOffset = window.innerWidth <= 899 ? 64 : 16;
    var railHeight = rail ? rail.getBoundingClientRect().height : 0;
    var desiredTop = headerOffset + railHeight + 12;
    var rect = results.getBoundingClientRect();
    if (rect.top < desiredTop) {
      window.scrollTo({
        top: Math.max(0, window.scrollY + rect.top - desiredTop),
        left: window.scrollX,
        behavior: "smooth"
      });
    }
  }

  function scheduleRegionRebind(el, nextURL){
    if (!el || !nextURL) return;
    if (el.getAttribute("data-gosx-region-url") === nextURL) return;
    var regions = window.__gosx && window.__gosx.regions;
    if (regions && typeof regions.dispose === "function") {
      regions.dispose(el);
    }
    el.setAttribute("data-gosx-region-url", nextURL);
    if (pendingRebinds.indexOf(el) < 0) pendingRebinds.push(el);
    if (rebindTimer) clearTimeout(rebindTimer);
    rebindTimer = setTimeout(flushRebinds, 4000);
  }

  function loadPool(pageHref, opts){
    var region = poolRegion();
    var results = document.getElementById("players-pool-results");
    if (!region || !results) return false;
    opts = opts || {};
    var parsed;
    try {
      parsed = new URL(pageHref, window.location.origin);
    } catch (_) {
      return false;
    }
    if (parsed.origin !== window.location.origin || parsed.pathname !== "/players") return false;
    var fragmentURL = buildFragmentURL("pool", parsed.search);
    var waiverURL = buildFragmentURL("waivers", parsed.search);

    if (activeController) {
      try { activeController.abort(); } catch (_) {}
    }
    activeController = typeof AbortController === "function" ? new AbortController() : null;
    var seq = ++requestSeq;
    results.classList.add("is-loading");

    var fetchOpts = {
      credentials: "same-origin",
      headers: {"Accept": "text/html", "X-Requested-With": "players-pool-live"}
    };
    if (activeController) fetchOpts.signal = activeController.signal;

    fetch(fragmentURL, fetchOpts).then(function(resp){
      if (!resp.ok || resp.redirected) {
        var err = new Error("pool fragment " + resp.status);
        err.status = resp.status;
        throw err;
      }
      return resp.text();
    }).then(function(markup){
      if (seq !== requestSeq) return;
      var currentRegion = poolRegion();
      var currentResults = document.getElementById("players-pool-results");
      if (!currentRegion || !currentResults) return;
      var doc = new DOMParser().parseFromString(markup, "text/html");
      var incomingResults = doc.getElementById("players-pool-results");
      if (!incomingResults) {
        currentResults.classList.remove("is-loading");
        if (opts.fallbackNavigate) window.location.assign(parsed.pathname + parsed.search);
        return;
      }

      var scrollX = window.scrollX;
      var scrollY = window.scrollY;
      currentResults.innerHTML = incomingResults.innerHTML;
      currentResults.classList.remove("is-loading");

      var form = currentRegion.querySelector(".pool-search-bar");
      var incomingForm = doc.querySelector(".pool-search-bar");
      syncHiddenInputs(form, incomingForm);
      syncClearButton(form, incomingForm);
      if (opts.syncInput && form && incomingForm) {
        var input = form.querySelector("#players-search");
        var incomingInput = incomingForm.querySelector("#players-search");
        if (input && incomingInput) {
          input.value = incomingInput.value || "";
          if (opts.focusSearch) {
            try { input.focus({preventScroll: true}); } catch (_) { input.focus(); }
          }
        }
      }
      syncFilters(currentRegion, doc, !!opts.closeDisclosure);

      scheduleRegionRebind(currentRegion, fragmentURL);
      var waivers = document.getElementById("waivers");
      if (waivers) scheduleRegionRebind(waivers, waiverURL);

      var nextPageURL = parsed.pathname + parsed.search;
      if (window.location.pathname + window.location.search !== nextPageURL) {
        window.history.replaceState(window.history.state, "", nextPageURL);
      }

      if (opts.scrollToRail) {
        scrollToResultsTopIfPast();
      } else if (Math.abs(window.scrollY - scrollY) > 1 || Math.abs(window.scrollX - scrollX) > 1) {
        window.scrollTo({left: scrollX, top: scrollY, behavior: "instant"});
      }
    }).catch(function(err){
      if (err && err.name === "AbortError") return;
      var currentResults = document.getElementById("players-pool-results");
      if (currentResults) currentResults.classList.remove("is-loading");
      if (opts.fallbackNavigate || (err && (err.status === 401 || err.status === 403))) {
        window.location.assign(parsed.pathname + parsed.search);
      }
    });
    return true;
  }

  document.addEventListener("input", function(event){
    var input = event.target;
    if (!input || input.id !== "players-search") return;
    var form = input.closest("form.pool-search-bar");
    if (!form || !poolRegion()) return;
    if (timer) clearTimeout(timer);
    timer = setTimeout(function(){
      timer = null;
      loadPool(buildSearchPageURL(form), {syncInput: false, closeDisclosure: false, scrollToRail: false, fallbackNavigate: false});
    }, 220);
  });

  document.addEventListener("submit", function(event){
    var form = event.target;
    if (!form || !form.matches || !form.matches("form.pool-search-bar")) return;
    if (!poolRegion() || !document.getElementById("players-pool-results")) return;
    event.preventDefault();
    event.stopImmediatePropagation();
    if (timer) {
      clearTimeout(timer);
      timer = null;
    }
    loadPool(buildSearchPageURL(form), {syncInput: false, closeDisclosure: false, scrollToRail: false, fallbackNavigate: true});
  }, true);

  document.addEventListener("click", function(event){
    if (event.defaultPrevented || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    var refreshBtn = event.target && event.target.closest && event.target.closest('[data-gosx-set="$players.state.refresh"]');
    if (refreshBtn && pendingRebinds.length) {
      flushRebinds();
      return;
    }
    var anchor = event.target && event.target.closest && event.target.closest("a[href]");
    if (!anchor) return;
    var region = poolRegion();
    if (!region || !region.contains(anchor)) return;
    var isFilter = !!anchor.closest(".pool-filter-disclosure");
    var isClear = anchor.classList.contains("pool-search-clear") || !!anchor.closest(".empty-tape");
    var isPage = !!anchor.closest(".pool-pagination");
    if (!isFilter && !isClear && !isPage) return;
    var href = anchor.getAttribute("href") || "";
    if (href.indexOf("/players") !== 0) return;
    event.preventDefault();
    event.stopImmediatePropagation();
    if (timer) {
      clearTimeout(timer);
      timer = null;
    }
    loadPool(href, {
      syncInput: isClear || isFilter || isPage,
      focusSearch: anchor.classList.contains("pool-search-clear"),
      closeDisclosure: isFilter,
      scrollToRail: isPage,
      fallbackNavigate: true
    });
  }, true);

  document.addEventListener("gosx:hub:event", function(event){
    var name = event && event.detail && event.detail.event;
    if (name === "roster:changed" && pendingRebinds.length) {
      flushRebinds();
    }
  });

  document.addEventListener("gosx:navigate", function(){
    if (rebindTimer) {
      clearTimeout(rebindTimer);
      rebindTimer = null;
    }
    pendingRebinds = [];
  });
})();`
