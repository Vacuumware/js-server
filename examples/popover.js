/*
 * popover.js: a small feedback button for any page.
 *
 * Opening it fetches a timing token (jss.warm()); sending posts
 * {"message": "...", "path": location.pathname} to /in/<site>/popover.
 * The DOM is built with createElement and styled only through
 * element.style, so it works under a strict Content-Security-Policy.
 */
var MAX_LENGTH = 2000;

function el(tag, styles, text) {
  var node = document.createElement(tag);
  for (var k in styles) {
    if (Object.prototype.hasOwnProperty.call(styles, k)) {
      node.style[k] = styles[k];
    }
  }
  if (text) {
    node.textContent = text;
  }
  return node;
}

var font = "system-ui, -apple-system, Segoe UI, Roboto, sans-serif";

var button = el("button", {
  position: "fixed", right: "16px", bottom: "16px", zIndex: "2147483000",
  padding: "10px 16px", border: "0", borderRadius: "999px", cursor: "pointer",
  background: "#1f2937", color: "#ffffff", font: "600 15px/1.2 " + font,
  boxShadow: "0 2px 8px rgba(0,0,0,.25)"
}, "Feedback");
button.type = "button";
button.setAttribute("aria-expanded", "false");

var panel = el("form", {
  position: "fixed", right: "16px", bottom: "68px", zIndex: "2147483000",
  width: "min(320px, calc(100vw - 32px))", boxSizing: "border-box",
  padding: "14px", borderRadius: "12px", background: "#ffffff", color: "#111827",
  font: "15px/1.4 " + font, boxShadow: "0 8px 24px rgba(0,0,0,.25)", display: "none"
});
panel.setAttribute("role", "dialog");
panel.setAttribute("aria-label", "Send feedback");
panel.noValidate = true;

var label = el("label", { display: "block", marginBottom: "6px", fontWeight: "600" }, "Your feedback");
var message = el("textarea", {
  display: "block", width: "100%", minHeight: "96px", boxSizing: "border-box",
  padding: "8px", border: "1px solid #9ca3af", borderRadius: "8px", font: "inherit", resize: "vertical"
});
message.id = "jss-popover-message";
message.maxLength = MAX_LENGTH;
label.htmlFor = message.id;

/* Honeypot: hidden from people and assistive technology; bots fill it in. */
var honeypot = el("input", {
  position: "absolute", left: "-10000px", width: "1px", height: "1px", overflow: "hidden", opacity: "0"
});
honeypot.type = "text";
honeypot.name = "website";
honeypot.tabIndex = -1;
honeypot.autocomplete = "off";
honeypot.setAttribute("aria-hidden", "true");

var status = el("p", { margin: "8px 0 0", minHeight: "1.4em" });
status.setAttribute("role", "status");

var row = el("div", { display: "flex", gap: "8px", justifyContent: "flex-end", marginTop: "10px" });
var cancel = el("button", {
  padding: "8px 12px", border: "1px solid #9ca3af", borderRadius: "8px",
  background: "transparent", color: "inherit", font: "inherit", cursor: "pointer"
}, "Close");
cancel.type = "button";
var send = el("button", {
  padding: "8px 12px", border: "0", borderRadius: "8px",
  background: "#1f2937", color: "#ffffff", font: "inherit", cursor: "pointer"
}, "Send");
send.type = "submit";

row.appendChild(cancel);
row.appendChild(send);
panel.appendChild(label);
panel.appendChild(message);
panel.appendChild(honeypot);
panel.appendChild(status);
panel.appendChild(row);

function setOpen(open) {
  panel.style.display = open ? "block" : "none";
  button.setAttribute("aria-expanded", open ? "true" : "false");
  if (open) {
    jss.warm();
    message.focus();
  } else {
    button.focus();
  }
}

button.addEventListener("click", function () {
  setOpen(panel.style.display === "none");
});
cancel.addEventListener("click", function () {
  setOpen(false);
});
panel.addEventListener("keydown", function (e) {
  if (e.key === "Escape") {
    setOpen(false);
  }
});
panel.addEventListener("submit", function (e) {
  e.preventDefault();
  var text = message.value.slice(0, MAX_LENGTH);
  if (!text.replace(/\s/g, "")) {
    status.textContent = "Please write a message first.";
    return;
  }
  send.disabled = true;
  status.textContent = "Sending…";
  jss.send({ message: text, path: location.pathname }, { hp: honeypot.value }).then(function (res) {
    send.disabled = false;
    if (res.ok) {
      message.value = "";
      status.textContent = "Thank you!";
    } else {
      status.textContent = "Sorry, that did not work. Please try again later.";
    }
  });
});

function mount() {
  document.body.appendChild(panel);
  document.body.appendChild(button);
}

if (document.body) {
  mount();
} else {
  document.addEventListener("DOMContentLoaded", mount);
}
