/* js-server runtime: timing tokens and submissions for this site's modules. */
var JSS_BASE = (function () {
  try {
    return new URL(document.currentScript.src).origin;
  } catch (e) {
    return "";
  }
})();
var jssToken = null;
var jssPending = null;

function jssFresh() {
  return jssToken !== null && Date.now() - jssToken.at < jssToken.maxAge - 60000;
}

/* Without a known server origin nothing is sent, so visitor data never goes elsewhere. */
function jssRequest(path, extra) {
  if (!JSS_BASE) {
    return Promise.reject(new Error("js-server origin unknown"));
  }
  var opts = { mode: "cors", credentials: "omit", referrerPolicy: "no-referrer", cache: "no-store" };
  for (var k in extra) {
    if (Object.prototype.hasOwnProperty.call(extra, k)) {
      opts[k] = extra[k];
    }
  }
  return fetch(JSS_BASE + path, opts);
}

/* One token per page, shared by all modules. Resolves to the token or null. */
function jssGetToken() {
  if (jssFresh()) {
    return Promise.resolve(jssToken);
  }
  if (jssPending === null) {
    jssPending = jssRequest("/t/" + JSS_SITE, {})
      .then(function (r) {
        if (!r.ok) {
          throw new Error("token " + r.status);
        }
        return r.json();
      })
      .then(function (j) {
        jssToken = { value: j.token, minAge: j.min_age_ms, maxAge: j.max_age_ms, at: Date.now() };
        jssPending = null;
        return jssToken;
      }, function () {
        jssPending = null;
        return null;
      });
  }
  return jssPending;
}

function jssWait(ms) {
  return new Promise(function (resolve) {
    setTimeout(resolve, ms > 0 ? ms : 0);
  });
}

var jss = function (moduleName) {
  return {
    site: JSS_SITE,
    module: moduleName,
    warm: function () {
      try {
        jssGetToken();
      } catch (e) {}
    },
    send: function (data, opts) {
      var hp = opts && typeof opts.hp === "string" ? opts.hp : "";
      try {
        return jssGetToken().then(function (tok) {
          if (tok === null) {
            return { ok: false, status: 0 };
          }
          return jssWait(tok.minAge - (Date.now() - tok.at)).then(function () {
            return jssRequest("/in/" + JSS_SITE + "/" + moduleName, {
              method: "POST",
              keepalive: true,
              headers: { "Content-Type": "text/plain;charset=UTF-8" },
              body: JSON.stringify({ t: tok.value, hp: hp, data: data })
            });
          }).then(function (r) {
            if (r.status === 403 || r.status === 429) {
              jssToken = null;
            }
            return { ok: r.ok, status: r.status };
          });
        }).then(null, function () {
          return { ok: false, status: 0 };
        });
      } catch (e) {
        return Promise.resolve({ ok: false, status: 0 });
      }
    }
  };
};
