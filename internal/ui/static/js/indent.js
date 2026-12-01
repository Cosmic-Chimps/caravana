"use strict";

// caravana's own script for the Compose file editor (task 9v8b). The field is a plain <textarea>
// and works without it: Tab moves on, as in any form. With it, a textarea marked data-indent="2"
// takes Tab as indentation with spaces (YAML allows no tab characters):
//
// - Tab inserts the spaces at the caret; with a selection, it indents each selected line.
// - Shift+Tab removes up to that many leading spaces from the caret's line, or each selected line.
// - Enter starts the new line with the current line's indentation.
// - Esc, then Tab (or Shift+Tab), leaves the field as the browser does: one Esc arms the next key
//   only, so the page has no keyboard trap (WCAG 2.1.2).
//
// The hint that says so is drawn hidden ([data-indent-hint], its id in the textarea's
// data-indent-hint) and shown here. Edits go through execCommand("insertText") where the browser
// has it, so Ctrl/Cmd+Z undoes an indent, else through setRangeText. The form is swapped by htmx
// after a preview, so keys are read on the document and the hint is shown again on htmx:load.
// No inline script or style is used.
(function () {
  let armed = null; // the textarea whose next Tab leaves it, after an Esc

  function widthOf(area) {
    const n = parseInt(area.dataset.indent, 10);
    return n > 0 && n <= 8 ? n : 2;
  }

  // replace puts text in place of value[from, to), then selects [selStart, selEnd).
  function replace(area, from, to, text, selStart, selEnd) {
    area.focus();
    area.setSelectionRange(from, to);
    let done = false;
    try {
      done = text === "" ? document.execCommand("delete", false) : document.execCommand("insertText", false, text);
    } catch (e) {
      done = false;
    }
    if (!done || area.value.slice(from, from + text.length) !== text) {
      area.setRangeText(text, from, to, "end");
      area.dispatchEvent(new Event("input", { bubbles: true }));
    }
    area.setSelectionRange(selStart, selEnd);
  }

  // block gives the start of the first line the selection touches and the end of its last one.
  // A selection that ends at the start of a line doesn't take that line.
  function block(value, start, end) {
    const first = value.lastIndexOf("\n", start - 1) + 1;
    let last = end;
    if (end > start && value[end - 1] === "\n") {
      last = end - 1;
    }
    let stop = value.indexOf("\n", last);
    if (stop < 0) {
      stop = value.length;
    }
    return { first: first, stop: stop };
  }

  function indent(area) {
    const value = area.value;
    const start = area.selectionStart;
    const end = area.selectionEnd;
    const pad = " ".repeat(widthOf(area));
    if (start === end) {
      replace(area, start, end, pad, start + pad.length, start + pad.length);
      return;
    }
    const b = block(value, start, end);
    const lines = value.slice(b.first, b.stop).split("\n");
    let added = 0;
    const out = lines.map(function (line) {
      if (line === "") {
        return line; // no spaces on an empty line
      }
      added += pad.length;
      return pad + line;
    });
    const newStart = start === b.first || lines[0] === "" ? start : start + pad.length;
    replace(area, b.first, b.stop, out.join("\n"), newStart, end + added);
  }

  function outdent(area) {
    const value = area.value;
    const start = area.selectionStart;
    const end = area.selectionEnd;
    const width = widthOf(area);
    const b = block(value, start, end);
    const lines = value.slice(b.first, b.stop).split("\n");
    const starts = [];
    const removed = [];
    let at = b.first;
    const out = lines.map(function (line) {
      let n = 0;
      while (n < width && line[n] === " ") {
        n++;
      }
      starts.push(at);
      removed.push(n);
      at += line.length + 1;
      return line.slice(n);
    });
    if (removed.every(function (n) { return n === 0; })) {
      return;
    }
    // moved is where a position lands once the spaces before it on its lines are gone.
    function moved(p) {
      let shift = 0;
      for (let i = 0; i < starts.length && starts[i] < p; i++) {
        shift += Math.min(removed[i], p - starts[i]);
      }
      return p - shift;
    }
    replace(area, b.first, b.stop, out.join("\n"), moved(start), moved(end));
  }

  function newline(area) {
    const value = area.value;
    const start = area.selectionStart;
    const first = value.lastIndexOf("\n", start - 1) + 1;
    const lead = /^ */.exec(value.slice(first, start))[0];
    const text = "\n" + lead;
    replace(area, start, area.selectionEnd, text, start + text.length, start + text.length);
  }

  function editor(target) {
    return target instanceof HTMLTextAreaElement && target.dataset.indent !== undefined && !target.readOnly && !target.disabled ? target : null;
  }

  document.addEventListener("keydown", function (e) {
    const area = editor(e.target);
    if (!area || e.isComposing || e.keyCode === 229) {
      return;
    }
    if (e.key === "Shift" || e.key === "Control" || e.key === "Alt" || e.key === "Meta") {
      return; // a modifier alone keeps the Esc for the key it goes with
    }
    const wasArmed = armed === area;
    armed = null;
    if (e.key === "Escape") {
      armed = area;
      return;
    }
    if (e.ctrlKey || e.altKey || e.metaKey) {
      return;
    }
    if (e.key === "Tab") {
      if (wasArmed) {
        return; // the browser moves focus
      }
      e.preventDefault();
      if (e.shiftKey) {
        outdent(area);
      } else {
        indent(area);
      }
      return;
    }
    if (e.key === "Enter" && !e.shiftKey) {
      e.preventDefault();
      newline(area);
    }
  });

  document.addEventListener("focusout", function (e) {
    if (armed === e.target) {
      armed = null;
    }
  });

  // reveal shows the hints under root and names them as the description of their field.
  function reveal(root) {
    root.querySelectorAll("textarea[data-indent][data-indent-hint]").forEach(function (area) {
      const hint = document.getElementById(area.dataset.indentHint);
      if (!hint) {
        return;
      }
      hint.hidden = false;
      const ids = (area.getAttribute("aria-describedby") || "").split(/\s+/).filter(Boolean);
      if (ids.indexOf(hint.id) < 0) {
        ids.push(hint.id);
        area.setAttribute("aria-describedby", ids.join(" "));
      }
    });
  }

  reveal(document);
  document.addEventListener("htmx:load", function (e) {
    if (e.target && e.target.querySelectorAll) {
      reveal(e.target.parentNode || e.target);
    }
  });
})();
