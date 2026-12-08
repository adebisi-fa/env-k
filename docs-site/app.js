(function () {
  "use strict";

  /* ---------- theme ---------- */
  var root = document.documentElement;
  var toggle = document.getElementById("theme-toggle");

  function setTheme(theme) {
    root.dataset.theme = theme;
    try { localStorage.setItem("envk-docs-theme", theme); } catch (e) { /* private mode */ }
    if (toggle) {
      toggle.setAttribute("aria-label",
        "Switch to " + (theme === "dark" ? "light" : "dark") + " theme");
    }
  }

  if (toggle) {
    setTheme(root.dataset.theme === "dark" ? "dark" : "light");
    toggle.addEventListener("click", function () {
      setTheme(root.dataset.theme === "dark" ? "light" : "dark");
    });
  }

  /* ---------- section scrollspy ---------- */
  var links = Array.prototype.slice.call(document.querySelectorAll(".toc-link"));
  var byId = {};
  links.forEach(function (link) {
    byId[link.getAttribute("href").slice(1)] = link;
  });

  function setActive(id) {
    links.forEach(function (link) {
      var active = link === byId[id];
      link.classList.toggle("is-active", active);
      if (active) {
        link.setAttribute("aria-current", "true");
      } else {
        link.removeAttribute("aria-current");
      }
    });
  }

  var sections = Array.prototype.slice.call(document.querySelectorAll("main section[id]"));
  if ("IntersectionObserver" in window && sections.length) {
    var visible = {};
    var observer = new IntersectionObserver(function (entries) {
      entries.forEach(function (entry) {
        visible[entry.target.id] = entry.isIntersecting ? entry.boundingClientRect.top : null;
      });
      var bestId = null;
      var bestTop = Infinity;
      sections.forEach(function (section) {
        var top = visible[section.id];
        if (typeof top === "number" && top >= 0 && top < bestTop) {
          bestTop = top;
          bestId = section.id;
        }
      });
      if (!bestId) {
        // Nothing has crossed the top yet: use the last section above the fold.
        sections.forEach(function (section) {
          if (section.getBoundingClientRect().top <= 120) bestId = section.id;
        });
      }
      if (bestId) setActive(bestId);
    }, { rootMargin: "-84px 0px -55% 0px", threshold: [0, 0.01, 0.25] });
    sections.forEach(function (section) { observer.observe(section); });

    // A deep link (or the top of the page) should highlight immediately,
    // before the observer settles.
    var initial = location.hash ? location.hash.slice(1) : "overview";
    if (byId[initial]) setActive(initial);
  }

  /* ---------- request-flow tabs ---------- */
  var tabs = Array.prototype.slice.call(document.querySelectorAll(".step-tab"));
  var panels = Array.prototype.slice.call(document.querySelectorAll(".step-panel"));

  function selectTab(index, focus) {
    tabs.forEach(function (tab, i) {
      var selected = i === index;
      tab.setAttribute("aria-selected", selected ? "true" : "false");
      tab.tabIndex = selected ? 0 : -1;
      var panel = document.getElementById(tab.getAttribute("aria-controls"));
      if (panel) panel.hidden = !selected;
    });
    if (focus && tabs[index]) tabs[index].focus();
  }

  tabs.forEach(function (tab, index) {
    tab.addEventListener("click", function () { selectTab(index, false); });
    tab.addEventListener("keydown", function (event) {
      var next = null;
      if (event.key === "ArrowRight") next = (index + 1) % tabs.length;
      if (event.key === "ArrowLeft") next = (index - 1 + tabs.length) % tabs.length;
      if (event.key === "Home") next = 0;
      if (event.key === "End") next = tabs.length - 1;
      if (next !== null) {
        event.preventDefault();
        selectTab(next, true);
      }
    });
  });

  if (tabs.length) selectTab(0, false);
})();
