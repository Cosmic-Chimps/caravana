"use strict";

// caravana's own script for the console. Everything else on the page is
// plain HTML and htmx (vendored beside this file). This file only does what
// HTML can't:
//
//   - tell the live indicator what the page's event stream is doing,
//   - leave a page whose sign-in ended, or keep what was typed on it,
//   - let htmx show a form the server refused (422, 502),
//   - copy a value to the clipboard,
//   - keep a live region's open rows open when it is drawn again,
//   - keep a delete button off until the app's name has been typed,
//   - say which theme "Match the system" would pick right now.
//
// Why it looks like this, for a reader new to browser JavaScript:
//
//   - The whole file is one function that calls itself at once (an IIFE), so
//     the names inside it can't clash with names from other scripts.
//   - Instead of attaching a handler to every button and indicator, one
//     handler is attached to `document`. Events "bubble" up from the element
//     they happen on, so the handler sees them all, including ones from
//     elements htmx adds to the page later.
//   - The Content-Security-Policy forbids inline scripts, so there is no
//     onclick="..." anywhere. Markup says what it is with data-* attributes,
//     and this file reacts to them.
(function () {
  // How long "Copied" stays on a copy button before the label comes back.
  const COPIED_FOR_MS = 2000;

  // ---- The live indicator ------------------------------------------------
  //
  // The page's <body> opens a server-sent events stream (htmx's SSE
  // extension). The extension reports on it with three events, which bubble
  // up to `document`:
  //
  //   htmx:sseOpen   the stream connected (also after every reconnect)
  //   htmx:sseError  the connection dropped; the browser retries by itself
  //   htmx:sseClose  the stream was closed. detail.type is "message" when
  //                  the server's own `ended` event closed it (the session
  //                  ended); any other type is just the page going away.
  //
  // The indicator is the element marked data-live-indicator. CSS shows it
  // only once it has a data-state, and draws a different shape for each
  // state, so the status never depends on color alone.
  function setLive(state, text, linkText) {
    const indicator = document.querySelector("[data-live-indicator]");
    if (!indicator) {
      return;
    }
    const label = indicator.querySelector("[data-live-text]");
    indicator.dataset.state = state;
    // textContent (never innerHTML) puts the words in as text, not markup.
    label.textContent = text;
    if (linkText) {
      // "Signed out. " followed by a link back to the sign-in page, which
      // returns to the page the admin was on.
      const link = document.createElement("a");
      link.href = "/login?next=" + encodeURIComponent(location.pathname + location.search);
      link.textContent = linkText;
      label.append(link);
    }
  }

  document.addEventListener("htmx:sseOpen", function () {
    setLive("live", "live");
  });

  document.addEventListener("htmx:sseError", function () {
    setLive("reconnecting", "Reconnecting…");
  });

  document.addEventListener("htmx:sseClose", function (event) {
    if (event.detail && event.detail.type === "message") {
      signedOut();
    }
  });

  // ---- When the sign-in ends ------------------------------------------------
  //
  // The sign-in can end while a page is open: signed out in another tab, the
  // person removed, the 12-hour idle or 7-day limit. Three things say so: the
  // stream's `ended` (above), a part or an htmx form answered 401 with an
  // HX-Redirect to the sign-in page (in case the stream was down when it
  // ended), and the terminal page's script, which sends the event
  // "caravana:signed-out" when its shell was closed for that reason.
  //
  // A page with nothing typed on it goes to the sign-in page, which comes back
  // here afterwards. location.replace leaves no history entry, so Back doesn't
  // return to the data the page drew. A page with something typed stays, so
  // the draft isn't lost: the panel [data-signed-out] says what happened, and
  // everything else in <main> is hidden and made inert, but the forms with
  // something typed in them. The draft lives only in the page: nothing of it
  // is written anywhere.
  let ended = false;

  function here() {
    return location.pathname + location.search;
  }

  function signInAddress(next) {
    return "/login?next=" + encodeURIComponent(next) + "&expired=1";
  }

  // changed says whether a field holds something other than what the page
  // drew. The default* properties are what the HTML said.
  function changed(field) {
    if (field.disabled || !field.name || field.matches("[data-confirm-name]")) {
      return false;
    }
    switch (field.type) {
      case "hidden":
      case "submit":
      case "button":
      case "reset":
      case "image":
        return false;
      case "checkbox":
      case "radio":
        return field.checked !== field.defaultChecked;
      case "file":
        return Boolean(field.files && field.files.length > 0);
    }
    if (field.tagName === "SELECT") {
      const options = Array.from(field.options);
      if (field.multiple) {
        return options.some(function (o) {
          return o.selected !== o.defaultSelected;
        });
      }
      // A select whose HTML marks no option shows its first one.
      let drawn = options.findIndex(function (o) {
        return o.defaultSelected;
      });
      if (drawn < 0 && options.length > 0) {
        drawn = 0;
      }
      return field.selectedIndex !== drawn;
    }
    return "defaultValue" in field && field.value !== field.defaultValue;
  }

  // drafts are the forms of <main> that send something (a GET form is a
  // filter, not a draft) and have a field changed since the page drew them.
  function drafts(main) {
    return Array.from(main.querySelectorAll("form")).filter(function (form) {
      const sends = form.method === "post" || ["hx-post", "hx-put", "hx-patch", "hx-delete"].some(function (a) {
        return form.hasAttribute(a);
      });
      return sends && Array.from(form.elements).some(changed);
    });
  }

  // hideAllBut hides and makes inert every element of root but the kept
  // ones and the elements that hold them, walking down only where something
  // is kept.
  function hideAllBut(root, kept) {
    const holds = new Set();
    kept.forEach(function (element) {
      for (let node = element.parentElement; node && node !== root; node = node.parentElement) {
        holds.add(node);
      }
    });
    (function walk(parent) {
      Array.from(parent.children).forEach(function (child) {
        if (kept.indexOf(child) >= 0) {
          return;
        }
        if (holds.has(child)) {
          walk(child);
          return;
        }
        child.inert = true;
        child.hidden = true;
      });
    })(root);
  }

  function signedOut() {
    if (ended) {
      return;
    }
    ended = true;
    setLive("signed-out", "Signed out. ", "Sign in again.");
    const main = document.getElementById("main");
    const panel = main && main.querySelector("[data-signed-out]");
    const typed = main ? drafts(main) : [];
    if (!panel || typed.length === 0) {
      location.replace(signInAddress(here()));
      return;
    }
    // A field may belong to a form without sitting inside it (form="id");
    // it stays in view with its label.
    const kept = typed.concat([panel]);
    typed.forEach(function (form) {
      Array.from(form.elements).forEach(function (field) {
        if (!form.contains(field)) {
          kept.push(field.closest("label") || field);
        }
      });
    });
    hideAllBut(main, kept);
    panel.querySelector("[data-signed-out-leave]").href = signInAddress(here());
    const newTab = panel.querySelector("[data-signed-out-new-tab]");
    newTab.target = "_blank";
    newTab.rel = "noopener";
    panel.setAttribute("role", "alert");
    panel.hidden = false;
    panel.scrollIntoView({ block: "start" });
  }

  document.addEventListener("caravana:signed-out", signedOut);

  // htmx follows HX-Redirect by itself, which would lose a draft. The 401 the
  // server sends with it means the sign-in ended: take it over here.
  document.addEventListener("htmx:beforeOnLoad", function (event) {
    const xhr = event.detail.xhr;
    if (xhr && xhr.status === 401 && xhr.getResponseHeader("HX-Redirect")) {
      event.preventDefault();
      signedOut();
    }
  });

  // ---- Refused forms -----------------------------------------------------
  //
  // htmx throws away an answer whose status is 4xx or 5xx, which would leave
  // a refused form looking as if nothing happened. The server answers a
  // refused form with the form again, errors under their fields, and one of
  // these three statuses (422: something typed is wrong; 409: the app changed
  // since the form was opened; 502: Nomad or the registry couldn't be used).
  // Swap those in.
  document.addEventListener("htmx:beforeSwap", function (event) {
    const status = event.detail.xhr.status;
    if (status === 422 || status === 409 || status === 502) {
      event.detail.shouldSwap = true;
      event.detail.isError = false;
    }
  });

  // ---- Rows that stay open ------------------------------------------------
  //
  // A live region (the Schedules list) is drawn again by the server on a
  // notice, and its rows are <details> elements with stable ids. Before htmx
  // swaps a region in, this remembers which of them are open and which are
  // closed; after, it puts them back. So a refresh never closes the row being
  // read, or opens again one the reader closed. A row that is new keeps what
  // the server drew.
  let openRows = null;

  document.addEventListener("htmx:beforeSwap", function (event) {
    const target = event.detail.target;
    openRows = null;
    if (!target || !event.detail.shouldSwap) {
      return;
    }
    openRows = new Map();
    target.querySelectorAll("details[id]").forEach(function (row) {
      openRows.set(row.id, row.open);
    });
  });

  document.addEventListener("htmx:afterSwap", function (event) {
    const target = event.detail.target;
    const state = openRows;
    openRows = null;
    if (!target || !state) {
      return;
    }
    target.querySelectorAll("details[id]").forEach(function (row) {
      if (state.has(row.id)) {
        row.open = state.get(row.id);
      }
    });
  });

  // ---- Copy buttons ------------------------------------------------------
  //
  // <button data-copy="token-value"> copies the text of the element whose
  // id is token-value, then says "Copied" for a moment.

  // One pending "put the label back" timer per button, so clicking twice in
  // a row doesn't restore the label too early.
  const restoreTimers = new WeakMap();

  function say(button, text) {
    if (button.dataset.label === undefined) {
      button.dataset.label = button.textContent;
    }
    button.textContent = text;
    window.clearTimeout(restoreTimers.get(button));
    restoreTimers.set(
      button,
      window.setTimeout(function () {
        button.textContent = button.dataset.label;
        delete button.dataset.label;
      }, COPIED_FOR_MS)
    );
  }

  // Select the element's text, so Ctrl+C or Cmd+C finishes the job when the
  // clipboard can't be written (for instance on plain http:// to another
  // host, where browsers hide navigator.clipboard).
  function selectText(element) {
    const range = document.createRange();
    range.selectNodeContents(element);
    const selection = window.getSelection();
    selection.removeAllRanges();
    selection.addRange(range);
  }

  document.addEventListener("click", function (event) {
    const button = event.target.closest("[data-copy]");
    if (!button) {
      return;
    }
    const source = document.getElementById(button.dataset.copy);
    if (!source) {
      return;
    }
    const text = source.textContent.trim();

    // navigator.clipboard.writeText returns a promise: .then runs when it
    // worked, .catch when the browser refused.
    const write = navigator.clipboard
      ? navigator.clipboard.writeText(text)
      : Promise.reject(new Error("clipboard unavailable"));
    write.then(
      function () {
        say(button, "Copied");
      },
      function () {
        selectText(source);
        say(button, "Selected. Copy it now.");
      }
    );
  });

  // ---- Delete needs the name typed ---------------------------------------
  //
  // <input data-confirm-name="blog"> sits in a form with a submit button. The
  // button starts enabled in the HTML, so the form works without this file
  // (the server checks the name too, and is the real guard); here it is
  // disabled until the input holds exactly the name. The button's own text
  // doesn't change, and the input is labeled, so nothing relies on seeing
  // the button's state.

  function confirmButton(input) {
    const form = input.form;
    return form ? form.querySelector('button[type="submit"]') : null;
  }

  function matches(input) {
    return input.value === input.dataset.confirmName;
  }

  function syncConfirm(input) {
    const button = confirmButton(input);
    if (button) {
      button.disabled = !matches(input);
    }
  }

  function syncAllConfirms() {
    document.querySelectorAll("input[data-confirm-name]").forEach(syncConfirm);
  }

  // "input" fires on every keystroke, paste and autofill. One handler on
  // `document` covers the field wherever it is.
  document.addEventListener("input", function (event) {
    if (event.target.matches && event.target.matches("input[data-confirm-name]")) {
      syncConfirm(event.target);
    }
  });

  // A submit the button state didn't stop (Enter in the field, a script
  // race) still has to carry the name. The server checks it again.
  document.addEventListener("submit", function (event) {
    const input = event.target.querySelector && event.target.querySelector("input[data-confirm-name]");
    if (input && !matches(input)) {
      event.preventDefault();
      input.focus();
    }
  });

  // ---- Buttons that only work with this file ------------------------------
  //
  // A copy button does nothing without script, so the server sends it
  // hidden, and it appears here.
  function revealScriptButtons() {
    document.querySelectorAll("[data-copy][hidden]").forEach(function (button) {
      button.hidden = false;
    });
  }

  // ---- The system's theme -------------------------------------------------
  //
  // Settings › Appearance has an option "Match the system". Only the browser
  // knows what the system chose (the server sees no such thing), so each
  // [data-system-theme] element, empty in the HTML, gets " (now light)" or
  // " (now dark)". Without script it stays empty, and the option reads
  // "Match the system".
  function showSystemTheme() {
    const light = window.matchMedia("(prefers-color-scheme: light)").matches;
    document.querySelectorAll("[data-system-theme]").forEach(function (word) {
      word.textContent = light ? " (now light)" : " (now dark)";
    });
  }

  function start() {
    revealScriptButtons();
    syncAllConfirms();
    showSystemTheme();
  }

  // The script is loaded with `defer`, so the page is already parsed.
  start();
  // Coming back to a page from the back/forward cache keeps what was typed.
  window.addEventListener("pageshow", syncAllConfirms);
})();
