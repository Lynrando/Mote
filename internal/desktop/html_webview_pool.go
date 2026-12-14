package desktop

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/tiptap"
	"github.com/Lynrando/Mote/internal/ui/contracts"
)

const (
	// DefaultMaxLiveHTMLWebViews bounds simultaneous native OS WebViews per window
	// so long documents with many HTML blocks never spawn unbounded browser processes.
	DefaultMaxLiveHTMLWebViews = 6
	// DefaultSecondaryMaxLiveHTMLWebViews caps simultaneous live native WebViews inside
	// floating secondary windows (pinned notes and standalone external Markdown windows).
	DefaultSecondaryMaxLiveHTMLWebViews = 2
	// DefaultMaxCachedHTMLSnapshots caps decoded Retina bitmap snapshots retained in memory.
	DefaultMaxCachedHTMLSnapshots = 24
	// defaultSharedMaxCachedHTMLSnapshots prevents unbounded metadata growth in the global
	// shared RGBA snapshot cache while keeping DefaultMaxCachedHTMLSnapshotBytes (128 MiB) as
	// the governing memory budget across windows.
	defaultSharedMaxCachedHTMLSnapshots = 256
	// maxCachedHTMLGeometryEntries caps the per-pool LRU caches for measured heights and radii.
	maxCachedHTMLGeometryEntries = 256
	// maxActiveOverflowHashEntries retains at most the active frame's >2 MiB rawHTML string
	// headers so overflow blocks skip per-frame SHA-256 while releasing backing memory in EndFrame.
	maxActiveOverflowHashEntries = 2
	// DefaultMaxCachedHTMLSnapshotBytes caps total decoded RGBA pixel bytes retained across
	// cached Retina bitmap snapshots (128 MiB).
	DefaultMaxCachedHTMLSnapshotBytes int64 = 128 << 20
	// DefaultMaxCachedHTMLHashes caps per-slotKey SHA-256 cache entries retained in memory
	// so unchanged overflow HTML blocks incur zero allocation and zero hashing per frame.
	DefaultMaxCachedHTMLHashes = 256
	// DefaultMaxCachedHTMLHashBytes caps total rawHTML bytes retained across per-slotKey
	// SHA-256 hash cache entries (16 MiB).
	DefaultMaxCachedHTMLHashBytes int64 = 16 << 20
	// maxSingleCachedHTMLHashBytes skips caching oversized single rawHTML payloads (> 2 MiB)
	// so one huge inline HTML block never pins excess RAM or thrashes hashCache.
	maxSingleCachedHTMLHashBytes int64 = 2 << 20
	// DefaultHTMLIdleReclaimDelay keeps warm WebViews alive across quick note/Home round-trips
	// before reclaiming idle WebKit helper process memory back to zero.
	DefaultHTMLIdleReclaimDelay = 45 * time.Second
	// DefaultHTMLSpareIdleReclaimDelay reclaims an unused prewarmed blank WebView after 60s
	// even when zero live slots are mounted.
	DefaultHTMLSpareIdleReclaimDelay = 60 * time.Second
	// DefaultMaxNewHTMLWebViewsPerFrame caps brand-new native WebView allocations per frame so
	// documents with multiple htmlBlocks mount quickly after Frame 1 without stalling the UI thread.
	DefaultMaxNewHTMLWebViewsPerFrame = 2
	// DefaultHTMLSnapshotDelay waits briefly after layout settles before invoking
	// WKWebView.takeSnapshot (whose PNG encode runs on macOS's main AppKit thread), keeping
	// initial note open snappy while populating Retina snapshots before the user scrolls away.
	DefaultHTMLSnapshotDelay = 600 * time.Millisecond
	htmlSnapshotStagger      = 250 * time.Millisecond
	htmlWebViewWarmDelay     = 4 * time.Millisecond
	// DefaultHTMLPrewarmDelay waits briefly after launch before allocating a single idle spare
	// WKWebView (only when the workspace actually contains visible htmlBlocks) so startup stays fast.
	DefaultHTMLPrewarmDelay = 1200 * time.Millisecond
	// htmlPaintRevealFallbackDelay caps how long a snapshot/mask waits for double-rAF paint commit
	// if macOS throttles requestAnimationFrame (e.g. occluded window or Low Power Mode).
	htmlPaintRevealFallbackDelay = 180 * time.Millisecond
	// htmlSnapshotLoadWaitCap keeps a cached Retina snapshot visible while external CDN assets finish
	// loading after double-rAF, without delaying interactivity indefinitely if an external host hangs.
	htmlSnapshotLoadWaitCap = 450 * time.Millisecond
	htmlDiskDecodeWorkers   = 2

	// DefaultTopGlassGuardDIP spans the 54pt floating topbar plus 14pt of downward Liquid Glass
	// blur-kernel reach so pills scrolling over a live native WebView never sample transparent-black OpHole pixels.
	DefaultTopGlassGuardDIP float32 = 68

	htmlMinHeightDIP       = 24
	htmlMaxHeightDIP       = 2400
	htmlMaxCornerRadiusDIP = 120
	// macOS uses Core Animation's continuous supercircle corners (contExtent = 1.528665),
	// which lift off straight edges slightly earlier than CSS circular border-radius.
	// Scaling detected circular radii by 0.88 keeps max curve intrusion <= ~0.12pt at r=16pt
	// so 1px CSS border arcs remain intact while cutting away >92% of the outer corner triangle.
	darwinContinuousCornerScale = 0.88

	htmlHeightTitlePrefix = "__mote_h:"
	htmlPaintTitlePrefix  = "__mote_p:"
)

// HTMLBlockCSP locks rendered HTML blocks into a zero-exfiltration sandbox:
// inline CSS/JS/SVG/Canvas, read-only local vault blobs (mote-asset://<sha256>),
// and read-only HTTPS static assets (e.g. CDN charting libs) work seamlessly while
// fetch/XHR/WebSocket/iframes/forms and local 127.0.0.1 probes are blocked.
const HTMLBlockCSP = "default-src 'none'; " +
	"script-src 'unsafe-inline' 'unsafe-eval' https: data: blob:; " +
	"style-src 'unsafe-inline' https: data:; " +
	"img-src mote-asset: https: data: blob:; " +
	"font-src https: data:; " +
	"media-src mote-asset: https: data: blob:; " +
	"worker-src blob:; " +
	"connect-src 'none'; " +
	"frame-src 'none'; " +
	"object-src 'none'; " +
	"base-uri 'none'; " +
	"form-action 'none';"

const htmlBlockPreloadJS = `(function(){
  if (window.__moteHTMLInit) return;
  window.__moteHTMLInit = true;
  var lastReportedH = -1;
  var lastReportedR = '';
  var paintedReported = false;
  var paintScheduled = false;
  var rafId = 0;

  var titleQueue = [];
  var titleDrainTimer = 0;
  function drainTitleQueue() {
    titleDrainTimer = 0;
    if (!titleQueue.length) return;
    var next = titleQueue.shift();
    document.title = next;
    if (titleQueue.length) {
      titleDrainTimer = setTimeout(drainTitleQueue, 4);
    }
  }
  function enqueueTitle(t) {
    if (!t) return;
    if (!titleDrainTimer && titleQueue.length === 0) {
      document.title = t;
      titleDrainTimer = setTimeout(drainTitleQueue, 4);
      return;
    }
    titleQueue.push(t);
    if (!titleDrainTimer) {
      titleDrainTimer = setTimeout(drainTitleQueue, 4);
    }
  }

  function toBase64URL(str) {
    try {
      if (typeof TextEncoder !== 'undefined' && typeof btoa === 'function') {
        var bytes = new TextEncoder().encode(str);
        var bin = '';
        for (var i = 0; i < bytes.length; i++) bin += String.fromCharCode(bytes[i]);
        return btoa(bin).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
      }
    } catch (_) {}
    return encodeURIComponent(str);
  }

  function utf8ByteLength(str) {
    try {
      if (typeof TextEncoder !== 'undefined') {
        return new TextEncoder().encode(str).length;
      }
    } catch (_) {}
    return unescape(encodeURIComponent(str)).length;
  }

  function sendIPC(payloadObj) {
    var gen = (typeof window.__moteGen === 'number') ? window.__moteGen : 0;
    if (gen <= 0) return false;
    enqueueTitle('__mote_ipc:' + gen + ':' + toBase64URL(JSON.stringify(payloadObj)));
    return true;
  }

  var MAX_STATE_BYTES = 65536;
  var stateLoadedGen = -1;
  var currentState = {};
  var dataListeners = [];
  var themeListeners = [];
  var nextQuerySeq = 1;
  var pendingQueries = {};

  function cloneJSONValue(v) {
    if (v === undefined) return {};
    return JSON.parse(JSON.stringify(v));
  }
  function isPlainObject(v) {
    return !!v && typeof v === 'object' && !Array.isArray(v);
  }
  function ensureStateLoaded() {
    var gen = (typeof window.__moteGen === 'number') ? window.__moteGen : 0;
    if (gen !== stateLoadedGen && typeof window.__moteInitState !== 'undefined') {
      stateLoadedGen = gen;
      try {
        currentState = cloneJSONValue(window.__moteInitState);
      } catch (_) {
        currentState = {};
      }
    }
  }

  window.__moteSyncState = function(nextVal) {
    stateLoadedGen = (typeof window.__moteGen === 'number') ? window.__moteGen : 0;
    try {
      currentState = cloneJSONValue(nextVal);
    } catch (_) {
      currentState = {};
    }
  };

  window.__moteResolveQuery = function(reqId, ok, payload) {
    var entry = pendingQueries[reqId];
    if (!entry) return;
    delete pendingQueries[reqId];
    clearTimeout(entry.timer);
    if (ok) {
      entry.resolve(payload);
    } else {
      entry.reject(new Error(typeof payload === 'string' ? payload : 'queryCollection failed'));
    }
    scheduleReport();
  };

  window.__moteNotifyDataChange = function() {
    var copy = dataListeners.slice();
    for (var i = 0; i < copy.length; i++) {
      try { copy[i](); } catch (_) {}
    }
    scheduleReport();
  };

  window.mote = {
    getState: function() {
      ensureStateLoaded();
      return cloneJSONValue(currentState);
    },
    setState: function(patchOrValue, opts) {
      ensureStateLoaded();
      var replace = !!(opts && opts.replace);
      var next;
      if (replace || !isPlainObject(currentState) || !isPlainObject(patchOrValue)) {
        next = (patchOrValue === undefined) ? {} : cloneJSONValue(patchOrValue);
      } else {
        var patchCopy = cloneJSONValue(patchOrValue);
        next = cloneJSONValue(currentState);
        var keys = Object.keys(patchCopy);
        for (var i = 0; i < keys.length; i++) {
          next[keys[i]] = patchCopy[keys[i]];
        }
      }
      var serialized = JSON.stringify(next);
      if (typeof serialized !== 'string') {
        serialized = '{}';
        next = {};
      }
      if (utf8ByteLength(serialized) > MAX_STATE_BYTES) {
        throw new RangeError('window.mote.setState: state exceeds 64 KiB limit');
      }
      currentState = next;
      sendIPC({ op: 'setState', state: serialized });
      scheduleReport();
      return cloneJSONValue(currentState);
    },
    navigate: function(target, opts) {
      if (typeof target !== 'string') return;
      var trimmed = target.trim();
      if (!trimmed) return;
      sendIPC({ op: 'navigate', target: trimmed, split: !!(opts && opts.split) });
    },
    queryCollection: function(collectionRef, opts) {
      return new Promise(function(resolve, reject) {
        var ref = (typeof collectionRef === 'string') ? collectionRef.trim() : '';
        if (!ref) {
          reject(new Error('window.mote.queryCollection: collectionRef is required'));
          return;
        }
        var reqId = 'q_' + (nextQuerySeq++) + '_' + Date.now();
        var view = (opts && typeof opts.view === 'string') ? opts.view : '';
        var limit = (opts && typeof opts.limit === 'number' && isFinite(opts.limit)) ? Math.floor(opts.limit) : 0;
        var timeoutMs = (opts && typeof opts.timeoutMs === 'number' && opts.timeoutMs > 0) ? opts.timeoutMs : 15000;
        var timer = setTimeout(function() {
          if (pendingQueries[reqId]) {
            delete pendingQueries[reqId];
            reject(new Error('window.mote.queryCollection timed out'));
          }
        }, timeoutMs);
        pendingQueries[reqId] = { resolve: resolve, reject: reject, timer: timer };
        if (!sendIPC({ op: 'queryCollection', reqId: reqId, collectionRef: ref, view: view, limit: limit })) {
          clearTimeout(timer);
          delete pendingQueries[reqId];
          reject(new Error('window.mote bridge not initialized'));
        }
      });
    },
    onDataChange: function(fn) {
      if (typeof fn !== 'function') return function() {};
      dataListeners.push(fn);
      return function() {
        var idx = dataListeners.indexOf(fn);
        if (idx >= 0) dataListeners.splice(idx, 1);
      };
    },
    onThemeChange: function(fn) {
      if (typeof fn !== 'function') return function() {};
      themeListeners.push(fn);
      return function() {
        var idx = themeListeners.indexOf(fn);
        if (idx >= 0) themeListeners.splice(idx, 1);
      };
    }
  };

  document.addEventListener('click', function(e) {
    if (!e || e.defaultPrevented) return;
    var el = e.target;
    while (el && el !== document) {
      if (el.getAttribute) {
        var wl = el.getAttribute('data-wikilink');
        if (wl && wl.trim()) {
          e.preventDefault();
          e.stopPropagation();
          var t = wl.trim();
          if (t.indexOf('[[') !== 0 && !/^mote:\/\//i.test(t)) {
            t = '[[' + t + ']]';
          }
          window.mote.navigate(t, { split: !!(e.metaKey || e.ctrlKey) });
          return;
        }
        if ((el.tagName || '').toUpperCase() === 'A') {
          var href = (el.getAttribute('href') || '').trim();
          if (/^mote:\/\//i.test(href)) {
            e.preventDefault();
            e.stopPropagation();
            window.mote.navigate(href, { split: !!(e.metaKey || e.ctrlKey) });
            return;
          }
        }
      }
      el = el.parentNode;
    }
  }, true);

  var IGNORE_TAGS = {
    STYLE: 1, SCRIPT: 1, LINK: 1, META: 1, TITLE: 1,
    NOSCRIPT: 1, TEMPLATE: 1, DEFS: 1, DESC: 1, METADATA: 1
  };

  function parseAlpha(colorStr) {
    if (!colorStr || colorStr === 'transparent' || colorStr === 'none') return 0;
    var m = colorStr.match(/rgba?\s*\(([^)]+)\)/i);
    if (!m) return 1;
    var raw = m[1].trim();
    var slash = raw.indexOf('/');
    if (slash >= 0) {
      var av = parseFloat(raw.slice(slash + 1).trim());
      if (raw.indexOf('%', slash) >= 0) av /= 100;
      return isNaN(av) ? 1 : av;
    }
    var parts = raw.split(/[\s,]+/);
    if (parts.length >= 4) {
      var a = parseFloat(parts[3]);
      if (parts[3].indexOf('%') >= 0) a /= 100;
      return isNaN(a) ? 1 : a;
    }
    return 1;
  }

  function hasVisibleBg(cs) {
    if (!cs) return false;
    if (cs.backgroundImage && cs.backgroundImage !== 'none') return true;
    return parseAlpha(cs.backgroundColor) > 0.01;
  }

  function hasVisibleBorder(cs) {
    if (!cs) return false;
    var sides = ['Top', 'Right', 'Bottom', 'Left'];
    for (var i = 0; i < sides.length; i++) {
      var s = sides[i];
      var st = cs['border' + s + 'Style'];
      var w = parseFloat(cs['border' + s + 'Width']) || 0;
      if (w > 0 && st && st !== 'none' && st !== 'hidden' && parseAlpha(cs['border' + s + 'Color']) > 0.01) {
        return true;
      }
    }
    return false;
  }

  function hasClipOverflow(cs) {
    if (!cs) return false;
    var ox = cs.overflowX || cs.overflow;
    var oy = cs.overflowY || cs.overflow;
    return (ox === 'hidden' || ox === 'clip') && (oy === 'hidden' || oy === 'clip');
  }

  function parseCornerPx(val, maxR) {
    if (!val) return 0;
    var parts = String(val).trim().split(/\s+/);
    var rx = parseFloat(parts[0]) || 0;
    var ry = parts.length > 1 ? (parseFloat(parts[1]) || 0) : rx;
    var r = Math.min(rx, ry);
    if (!isFinite(r) || r < 0.5) return 0;
    if (r > maxR) r = maxR;
    return Math.round(r * 10) / 10;
  }

  function readCSSRadii(cs, rect) {
    if (!cs || !rect || rect.width <= 0 || rect.height <= 0) return [0, 0, 0, 0];
    var maxR = Math.min(rect.width, rect.height) / 2;
    return [
      parseCornerPx(cs.borderTopLeftRadius, maxR),
      parseCornerPx(cs.borderTopRightRadius, maxR),
      parseCornerPx(cs.borderBottomRightRadius, maxR),
      parseCornerPx(cs.borderBottomLeftRadius, maxR)
    ];
  }

  function anyRadius(arr) {
    return arr && (arr[0] > 0 || arr[1] > 0 || arr[2] > 0 || arr[3] > 0);
  }

  function touchesRoot(rect, rootRect) {
    if (!rect || !rootRect || rect.width <= 0 || rect.height <= 0) return false;
    var tol = 2.5;
    return Math.abs(rect.left - rootRect.left) <= tol &&
      Math.abs(rect.right - rootRect.right) <= tol &&
      Math.abs(rect.top - rootRect.top) <= tol &&
      Math.abs(rect.bottom - rootRect.bottom) <= tol;
  }

  function singleVisualChild(parent) {
    if (!parent || !parent.childNodes) return null;
    var found = null;
    for (var i = 0; i < parent.childNodes.length; i++) {
      var n = parent.childNodes[i];
      if (n.nodeType === 3) {
        if (n.nodeValue && n.nodeValue.trim().length > 0) return null;
        continue;
      }
      if (n.nodeType !== 1) continue;
      var tag = (n.tagName || '').toUpperCase();
      if (IGNORE_TAGS[tag]) continue;
      if (found) return null;
      found = n;
    }
    return found;
  }

  function readSVGRectRadii(svg, rootRect) {
    try {
      var cur = svg;
      for (var depth = 0; depth < 3 && cur; depth++) {
        var first = null;
        var kids = cur.children || [];
        for (var i = 0; i < kids.length; i++) {
          var k = kids[i];
          var tag = (k.tagName || '').toUpperCase();
          if (IGNORE_TAGS[tag]) continue;
          first = k;
          break;
        }
        if (!first) return [0, 0, 0, 0];
        var ftag = (first.tagName || '').toUpperCase();
        if (ftag === 'G') {
          cur = first;
          continue;
        }
        if (ftag !== 'RECT') return [0, 0, 0, 0];
        var rRect = first.getBoundingClientRect();
        if (!touchesRoot(rRect, rootRect)) return [0, 0, 0, 0];
        var cs = getComputedStyle(first);
        var hasFill = cs.fill && cs.fill !== 'none' && parseAlpha(cs.fill) > 0.01 && (parseFloat(cs.fillOpacity) !== 0);
        var sw = parseFloat(cs.strokeWidth) || 0;
        var hasStroke = sw > 0 && cs.stroke && cs.stroke !== 'none' && parseAlpha(cs.stroke) > 0.01 && (parseFloat(cs.strokeOpacity) !== 0);
        if (!hasFill && !hasStroke) return [0, 0, 0, 0];
        var hasRx = first.hasAttribute('rx');
        var hasRy = first.hasAttribute('ry');
        var rxVal = (first.rx && first.rx.baseVal) ? first.rx.baseVal.value : 0;
        var ryVal = (first.ry && first.ry.baseVal) ? first.ry.baseVal.value : 0;
        if (rxVal <= 0 && cs.rx && cs.rx !== 'auto') rxVal = parseFloat(cs.rx) || 0;
        if (ryVal <= 0 && cs.ry && cs.ry !== 'auto') ryVal = parseFloat(cs.ry) || 0;
        if (hasRx && !hasRy && ryVal === 0) ryVal = rxVal;
        if (hasRy && !hasRx && rxVal === 0) rxVal = ryVal;
        if (rxVal > 0 && ryVal <= 0) ryVal = rxVal;
        if (ryVal > 0 && rxVal <= 0) rxVal = ryVal;
        if (rxVal <= 0 && ryVal <= 0) return [0, 0, 0, 0];
        var bw = (first.width && first.width.baseVal) ? first.width.baseVal.value : 0;
        var bh = (first.height && first.height.baseVal) ? first.height.baseVal.value : 0;
        if (bw <= 0 || bh <= 0) return [0, 0, 0, 0];
        var sx = rRect.width / bw;
        var sy = rRect.height / bh;
        var maxR = Math.min(rRect.width, rRect.height) / 2;
        var rad = Math.min(rxVal * sx, ryVal * sy);
        if (!isFinite(rad) || rad < 0.5) return [0, 0, 0, 0];
        if (rad > maxR) rad = maxR;
        rad = Math.round(rad * 10) / 10;
        return [rad, rad, rad, rad];
      }
    } catch (_) {}
    return [0, 0, 0, 0];
  }

  function measureOuterRadii(root) {
    try {
      if (!root || !root.getBoundingClientRect || typeof getComputedStyle !== 'function') {
        return [0, 0, 0, 0];
      }
      var rootRect = root.getBoundingClientRect();
      if (rootRect.width <= 0 || rootRect.height <= 0) return [0, 0, 0, 0];

      var htmlEl = document.documentElement;
      if (htmlEl) {
        var hcs = getComputedStyle(htmlEl);
        var hr = readCSSRadii(hcs, rootRect);
        if (anyRadius(hr)) return hr;
      }

      var bodyEl = document.body;
      if (bodyEl) {
        var bcs = getComputedStyle(bodyEl);
        var br = readCSSRadii(bcs, bodyEl.getBoundingClientRect());
        if (anyRadius(br) && (hasVisibleBg(bcs) || hasVisibleBorder(bcs) || hasClipOverflow(bcs))) {
          return br;
        }
        // Respect explicit opaque rectangular body backgrounds rather than clipping corners away.
        if (hasVisibleBg(bcs) || hasVisibleBorder(bcs)) {
          return [0, 0, 0, 0];
        }
      }

      var cur = root;
      for (var depth = 0; depth < 6; depth++) {
        var child = singleVisualChild(cur);
        if (!child || !child.getBoundingClientRect) return [0, 0, 0, 0];
        var cRect = child.getBoundingClientRect();
        if (!touchesRoot(cRect, rootRect)) return [0, 0, 0, 0];
        var ccs = getComputedStyle(child);
        var cr = readCSSRadii(ccs, cRect);
        var styled = hasVisibleBg(ccs) || hasVisibleBorder(ccs) || hasClipOverflow(ccs);
        if (anyRadius(cr) && styled) {
          return cr;
        }
        var tag = (child.tagName || '').toUpperCase();
        if (tag === 'SVG') {
          if (anyRadius(cr)) return cr;
          return readSVGRectRadii(child, rootRect);
        }
        if (styled) {
          return [0, 0, 0, 0];
        }
        cur = child;
      }
    } catch (_) {}
    return [0, 0, 0, 0];
  }

  function measureHeight() {
    var root = document.getElementById('__mote_root') || document.body;
    if (!root) return 0;
    var rectH = root.getBoundingClientRect ? root.getBoundingClientRect().height : 0;
    var scrollH = root.scrollHeight || 0;
    var h = Math.ceil(Math.max(rectH, scrollH));
    return h > 0 ? h : 0;
  }

  function schedulePaintCommit() {
    if (paintedReported || paintScheduled) return;
    paintScheduled = true;
    requestAnimationFrame(function() {
      requestAnimationFrame(function() {
        paintScheduled = false;
        if (paintedReported) return;
        var root = document.getElementById('__mote_root') || document.body;
        if (!root) return;
        if (typeof window.innerWidth === 'number' && window.innerWidth < 16) return;
        var rr = root.getBoundingClientRect ? root.getBoundingClientRect() : null;
        if (rr && rr.width < 16) return;
        paintedReported = true;
        var gen = (typeof window.__moteGen === 'number') ? window.__moteGen : 0;
        if (gen > 0) {
          enqueueTitle('__mote_p:' + gen);
        }
      });
    });
  }

  function reportHeight() {
    rafId = 0;
    var root = document.getElementById('__mote_root') || document.body;
    if (!root) return;
    // Skip hidden 0x0 unplaced WebViews (e.g. clipped outside a scroll viewport) so narrow
    // 0px line-wrapping never pollutes cached layout heights or corner radii.
    if (typeof window.innerWidth === 'number' && window.innerWidth < 16) return;
    var rootRect = root.getBoundingClientRect ? root.getBoundingClientRect() : null;
    if (rootRect && rootRect.width < 16) return;
    var gen = (typeof window.__moteGen === 'number') ? window.__moteGen : 0;
    if (gen <= 0) return;
    var h = measureHeight();
    if (h <= 0) return;
    var radii = measureOuterRadii(root);
    var rStr = anyRadius(radii) ? radii.join(',') : '';
    if (!(lastReportedH > 0 && Math.abs(h - lastReportedH) < 1 && rStr === lastReportedR)) {
      lastReportedH = h;
      lastReportedR = rStr;
      enqueueTitle(rStr ? ('__mote_h:' + gen + ':' + h + ':' + rStr) : ('__mote_h:' + gen + ':' + h));
    }
    schedulePaintCommit();
  }

  function scheduleReport() {
    if (rafId) return;
    rafId = requestAnimationFrame(reportHeight);
  }

  window.__moteUpdateTheme = function(cssText, isDark) {
    var el = document.getElementById('__mote_theme');
    if (el) el.textContent = cssText;
    if (document.documentElement) {
      document.documentElement.dataset.theme = isDark ? 'dark' : 'light';
    }
    var copy = themeListeners.slice();
    for (var i = 0; i < copy.length; i++) {
      try { copy[i]({ dark: !!isDark, theme: isDark ? 'dark' : 'light' }); } catch (_) {}
    }
    scheduleReport();
  };

  function bindObservers() {
    var root = document.getElementById('__mote_root') || document.body;
    if (root && typeof ResizeObserver !== 'undefined') {
      try {
        var ro = new ResizeObserver(scheduleReport);
        ro.observe(root);
      } catch (_) {}
    }
    window.addEventListener('resize', scheduleReport);
    reportHeight();
    scheduleReport();
    setTimeout(reportHeight, 60);
    setTimeout(reportHeight, 250);
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', bindObservers, { once: true });
  } else {
    bindObservers();
  }
  window.addEventListener('load', scheduleReport);
})();`

// HTMLThemeTokens carries Mote's resolved palette and typography into rendered HTML blocks.
type HTMLThemeTokens struct {
	Dark     bool
	Bg       string
	PageBg   string
	Fg       string
	Muted    string
	Card     string
	Border   string
	Accent   string
	Link     string
	FontSans string
	FontMono string
}

// CurrentHTMLThemeTokens computes theme-matched CSS tokens from Mote's active design palette.
func CurrentHTMLThemeTokens(dark bool) HTMLThemeTokens {
	var tok HTMLThemeTokens
	tok.Dark = dark
	theme.WithDark(dark, func() {
		tok.Bg = colorToCSSHex(design.ColorSurfaceCanvas())
		tok.PageBg = colorToCSSHex(compositeColorOver(
			design.ColorSurfaceIslandCanvas(),
			design.ColorSurfaceWindowBackdrop(),
		))
		tok.Fg = colorToCSSHex(design.ColorForeground())
		tok.Muted = colorToCSSHex(design.ColorMutedForeground())
		tok.Card = colorToCSSHex(design.ColorSurfaceCard())
		tok.Border = colorToCSSHex(design.ColorBorder())
		tok.Accent = colorToCSSHex(design.ColorBrandAccent())
		tok.Link = colorToCSSHex(theme.Link())
		tok.FontSans = `-apple-system, BlinkMacSystemFont, "SF Pro Text", "Segoe UI", system-ui, sans-serif`
		tok.FontMono = `"SF Mono", ui-monospace, Menlo, Monaco, Consolas, monospace`
	})
	return tok
}

func compositeColorOver(fg, bg ui.Color) ui.Color {
	if fg.A == 255 {
		return fg
	}
	if fg.A == 0 {
		return ui.Color{R: bg.R, G: bg.G, B: bg.B, A: 255}
	}
	a := float64(fg.A) / 255.0
	inv := 1.0 - a
	return ui.Color{
		R: uint8(math.Round(float64(fg.R)*a + float64(bg.R)*inv)),
		G: uint8(math.Round(float64(fg.G)*a + float64(bg.G)*inv)),
		B: uint8(math.Round(float64(fg.B)*a + float64(bg.B)*inv)),
		A: 255,
	}
}

func colorToCSSHex(col ui.Color) string {
	if col.A == 255 {
		return fmt.Sprintf("#%02x%02x%02x", col.R, col.G, col.B)
	}
	return fmt.Sprintf("rgba(%d, %d, %d, %.3f)", col.R, col.G, col.B, float64(col.A)/255.0)
}

// BuildHTMLThemeCSS generates the injected `:root` CSS variables and calm base reset.
func BuildHTMLThemeCSS(t HTMLThemeTokens) string {
	scheme := "light"
	if t.Dark {
		scheme = "dark"
	}
	if t.Fg == "" {
		defaults := CurrentHTMLThemeTokens(t.Dark)
		t.Fg = defaults.Fg
		if t.Muted == "" {
			t.Muted = defaults.Muted
		}
		if t.Card == "" {
			t.Card = defaults.Card
		}
		if t.Border == "" {
			t.Border = defaults.Border
		}
		if t.Accent == "" {
			t.Accent = defaults.Accent
		}
		if t.Bg == "" {
			t.Bg = defaults.Bg
		}
		if t.PageBg == "" {
			t.PageBg = defaults.PageBg
		}
		if t.Link == "" {
			t.Link = defaults.Link
		}
	}
	if t.PageBg == "" {
		theme.WithDark(t.Dark, func() {
			t.PageBg = colorToCSSHex(compositeColorOver(
				design.ColorSurfaceIslandCanvas(),
				design.ColorSurfaceWindowBackdrop(),
			))
		})
	}
	if t.Link == "" {
		theme.WithDark(t.Dark, func() {
			t.Link = colorToCSSHex(theme.Link())
		})
	}
	if t.Link == "" {
		t.Link = t.Accent
	}
	if t.FontSans == "" {
		t.FontSans = `-apple-system, BlinkMacSystemFont, "SF Pro Text", system-ui, sans-serif`
	}
	if t.FontMono == "" {
		t.FontMono = `"SF Mono", ui-monospace, Menlo, monospace`
	}
	return fmt.Sprintf(`:root {
  color-scheme: %s;
  --mote-bg: %s;
  --mote-page-bg: %s;
  --mote-fg: %s;
  --mote-muted: %s;
  --mote-card: %s;
  --mote-border: %s;
  --mote-accent: %s;
  --mote-link: %s;
  --mote-font-sans: %s;
  --mote-font-mono: %s;
}
:where(html) {
  background: var(--mote-page-bg, var(--mote-bg));
}
:where(body) {
  background: transparent;
}
html, body {
  margin: 0;
  padding: 0;
  color: var(--mote-fg);
  font-family: var(--mote-font-sans);
  font-size: 14.5px;
  line-height: 1.6;
  overflow-x: auto;
  overflow-y: hidden;
  -webkit-font-smoothing: antialiased;
}
a { color: var(--mote-link, var(--mote-accent)); }
*, *::before, *::after { box-sizing: border-box; }
#__mote_root { display: flow-root; width: 100%%; }`,
		scheme, t.Bg, t.PageBg, t.Fg, t.Muted, t.Card, t.Border, t.Accent, t.Link, t.FontSans, t.FontMono)
}

var (
	htmlHeadOpenRe  = regexp.MustCompile(`(?is)<head\b[^>]*>`)
	htmlBodyOpenRe  = regexp.MustCompile(`(?is)<body\b[^>]*>`)
	htmlBodyCloseRe = regexp.MustCompile(`(?is)</body\s*>`)
	htmlTagOpenRe   = regexp.MustCompile(`(?is)<html\b[^>]*>`)
)

// BuildSandboxedHTMLDocument wraps rawHTML (fragment or full document) with Mote's strict CSP,
// theme CSS variables, generation tag, and `#__mote_root` height-measuring container.
func BuildSandboxedHTMLDocument(rawHTML string, gen uint64, tokens HTMLThemeTokens) string {
	return BuildSandboxedHTMLDocumentWithState(rawHTML, "", gen, tokens)
}

// BuildSandboxedHTMLDocumentWithState wraps rawHTML like BuildSandboxedHTMLDocument while seeding
// `window.__moteInitState` for `window.mote.getState()` when stateJSON carries persisted block state.
func BuildSandboxedHTMLDocumentWithState(rawHTML, stateJSON string, gen uint64, tokens HTMLThemeTokens) string {
	themeCSS := BuildHTMLThemeCSS(tokens)
	canonState := canonicalHTMLState(stateJSON)
	initScript := fmt.Sprintf(`<script>window.__moteGen=%d;</script>`, gen)
	if canonState != "{}" {
		initScript = fmt.Sprintf(`<script>window.__moteGen=%d;window.__moteInitState=%s;</script>`, gen, EscapeJSONForInlineScript(canonState))
	}
	headInject := fmt.Sprintf(
		`<meta charset="utf-8">`+
			`<meta name="viewport" content="width=device-width,initial-scale=1">`+
			`<meta http-equiv="Content-Security-Policy" content="%s">`+
			`<style id="__mote_theme">%s</style>`+
			`%s`,
		HTMLBlockCSP, themeCSS, initScript,
	)
	themeAttr := "light"
	if tokens.Dark {
		themeAttr = "dark"
	}

	trimmed := strings.TrimSpace(rawHTML)
	lower := strings.ToLower(trimmed)
	isFullDoc := strings.Contains(lower, "<html") || strings.Contains(lower, "<!doctype") || strings.Contains(lower, "<body")
	if !isFullDoc {
		return fmt.Sprintf(
			`<!DOCTYPE html><html data-theme="%s"><head>%s</head><body><div id="__mote_root">%s</div></body></html>`,
			themeAttr, headInject, rawHTML,
		)
	}

	doc := rawHTML
	if loc := htmlHeadOpenRe.FindStringIndex(doc); loc != nil {
		doc = doc[:loc[1]] + headInject + doc[loc[1]:]
	} else if loc := htmlTagOpenRe.FindStringIndex(doc); loc != nil {
		doc = doc[:loc[1]] + "<head>" + headInject + "</head>" + doc[loc[1]:]
	} else {
		doc = "<!DOCTYPE html><html data-theme=\"" + themeAttr + "\"><head>" + headInject + "</head>" + doc + "</html>"
	}

	if openLoc := htmlBodyOpenRe.FindStringIndex(doc); openLoc != nil {
		if closeLoc := htmlBodyCloseRe.FindStringIndex(doc[openLoc[1]:]); closeLoc != nil {
			absClose := openLoc[1] + closeLoc[0]
			doc = doc[:openLoc[1]] + `<div id="__mote_root">` + doc[openLoc[1]:absClose] + `</div>` + doc[absClose:]
		} else {
			doc = doc[:openLoc[1]] + `<div id="__mote_root">` + doc[openLoc[1]:] + `</div>`
		}
	}
	return doc
}

// ParsePaintTitle parses a double-rAF paint-commit notification title "__mote_p:<gen>".
func ParsePaintTitle(title string) (gen uint64, ok bool) {
	if !strings.HasPrefix(title, htmlPaintTitlePrefix) {
		return 0, false
	}
	g, err := strconv.ParseUint(title[len(htmlPaintTitlePrefix):], 10, 64)
	if err != nil || g == 0 {
		return 0, false
	}
	return g, true
}

// ParseHeightTitle parses a height notification title of the form "__mote_h:<gen>:<px>"
// (or the extended form "__mote_h:<gen>:<px>:<tl>,<tr>,<br>,<bl>").
func ParseHeightTitle(title string) (gen uint64, height float32, ok bool) {
	gen, height, _, ok = ParseLayoutTitle(title)
	return gen, height, ok
}

// ParseLayoutTitle parses a layout notification title emitted by htmlBlockPreloadJS:
// "__mote_h:<gen>:<px>" or "__mote_h:<gen>:<px>:<tl>,<tr>,<br>,<bl>".
func ParseLayoutTitle(title string) (gen uint64, height float32, radii [4]float32, ok bool) {
	if !strings.HasPrefix(title, htmlHeightTitlePrefix) {
		return 0, 0, [4]float32{}, false
	}
	rest := title[len(htmlHeightTitlePrefix):]
	parts := strings.SplitN(rest, ":", 3)
	if len(parts) < 2 || len(parts) > 3 {
		return 0, 0, [4]float32{}, false
	}
	g, err1 := strconv.ParseUint(parts[0], 10, 64)
	h, err2 := strconv.ParseFloat(parts[1], 64)
	if err1 != nil || err2 != nil || math.IsNaN(h) || math.IsInf(h, 0) || h <= 0 {
		return 0, 0, [4]float32{}, false
	}
	if h < htmlMinHeightDIP {
		h = htmlMinHeightDIP
	}
	if h > htmlMaxHeightDIP {
		h = htmlMaxHeightDIP
	}
	if len(parts) == 3 && parts[2] != "" {
		rParts := strings.Split(parts[2], ",")
		if len(rParts) != 4 {
			return 0, 0, [4]float32{}, false
		}
		for i, rp := range rParts {
			rv, err := strconv.ParseFloat(strings.TrimSpace(rp), 64)
			if err != nil || math.IsNaN(rv) || math.IsInf(rv, 0) || rv < 0 {
				return 0, 0, [4]float32{}, false
			}
			if rv < 0.5 {
				rv = 0
			} else if rv > htmlMaxCornerRadiusDIP {
				rv = htmlMaxCornerRadiusDIP
			}
			radii[i] = float32(rv)
		}
	}
	return g, float32(math.Ceil(h)), radii, true
}

func hasAnyCornerRadius(r [4]float32) bool {
	return r[0] > 0 || r[1] > 0 || r[2] > 0 || r[3] > 0
}

func cornerRadiiEqual(a, b [4]float32) bool {
	for i := range a {
		if math.Abs(float64(a[i]-b[i])) >= 0.25 {
			return false
		}
	}
	return true
}

// safeWebViewCornerRadii adapts CSS circular outer corner radii to mygo's WebView OpHole curve.
// On macOS, OpHole uses Core Animation continuous supercircle corners; scaling gently prevents
// shaving the shoulder of a 1px CSS border arc while removing >92% of the outer corner triangle.
func safeWebViewCornerRadii(r [4]float32, continuous bool) [4]float32 {
	var out [4]float32
	scale := float32(1.0)
	if continuous {
		scale = darwinContinuousCornerScale
	}
	for i, v := range r {
		if v < 0.5 {
			continue
		}
		out[i] = v * scale
	}
	return out
}

func applyOptionalRadii(el ui.Element, r [4]float32) ui.Element {
	if hasAnyCornerRadius(r) {
		el.Radius(r[0], r[1], r[2], r[3])
	}
	return el
}

// IsSafeExternalURL reports whether raw is an external http(s) URL safe to open in the OS browser.
func IsSafeExternalURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u == nil {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	return (scheme == "https" || scheme == "http") && u.Host != ""
}

// HTMLPoolConfig tunes per-window HTMLBlockPool limits and idle reclaim timing.
type HTMLPoolConfig struct {
	MaxLiveWebViews        int
	MaxCachedSnapshots     int
	MaxCachedSnapshotBytes int64
	MaxCachedHashes        int
	MaxCachedHashBytes     int64
	IdleReclaimDelay       time.Duration
	MaxNewWebViewsPerFrame int
	SnapshotDelay          time.Duration
	SyncCreate             bool

	// Optional process-wide shared WebView resources (ephemeral session, 128 MiB global snapshot
	// LRU, shared workspace disk store, and global 250ms snapshot capture stagger gate).
	// When nil, the pool operates independently with its own per-pool state.
	SharedResources *SharedHTMLPoolResources
	// UseSharedDiskStore opts this pool into reading and writing SharedResources' workspace disk
	// snapshot store. Leave false (fail-closed) for external Markdown and other non-vault windows.
	UseSharedDiskStore bool

	// Optional local disk snapshot cache settings (must stay outside synced dataDir).
	DiskCacheDir         string
	MaxDiskSnapshots     int
	MaxDiskSnapshotBytes int64
	DiskSnapshotTTL      time.Duration
	// ShouldPersistSlot acts as a fail-closed privacy gate: only slots returning ok=true and a
	// non-empty noteID are allowed to write PNG snapshots to disk (excludes Hidden, Trash,
	// history preview, lightbox, and external markdown files).
	ShouldPersistSlot func(slotKey string) (noteID string, ok bool)
	// IsWindowVisible optionally suppresses idle prewarm while the host window is hidden.
	IsWindowVisible func() bool
	// OnDiskLoaded is called asynchronously once the on-disk index finishes loading.
	OnDiskLoaded func(entryCount int)
	// TopGlassGuardDIP defines the top window band (in DIPs) where ready native WebView slots
	// composite opaque page background plus their cached Retina snapshot above OpHole so floating
	// Liquid Glass pills refract live card colors instead of transparent black. Defaults to
	// DefaultTopGlassGuardDIP (68); set negative to disable.
	TopGlassGuardDIP float32
	// IsGlassOverlayActive optionally reports when a transient glass overlay (floating hover
	// sidebar, command palette, drawer, or menu) hovers above the canvas so ready slots paint
	// their cached Retina snapshot above OpHole while the overlay is open.
	IsGlassOverlayActive func() bool
	// BridgeCallbacks optionally registers host handlers for `window.mote` inside HTML blocks.
	BridgeCallbacks HTMLBridgeCallbacks
}

// HTMLPoolStats reports live performance and memory telemetry for a window's HTMLBlockPool.
type HTMLPoolStats struct {
	LiveWebViews      int   `json:"live_webviews"`
	MaxLiveWebViews   int   `json:"max_live_webviews"`
	HasPrewarmedSpare bool  `json:"has_prewarmed_spare,omitempty"`
	TotalCreated      int64 `json:"total_created"`
	TotalRecycled     int64 `json:"total_recycled"`
	TotalDestroyed    int64 `json:"total_destroyed"`
	TotalEvictions    int64 `json:"total_evictions"`
	TotalPrewarmHits  int64 `json:"total_prewarm_hits,omitempty"`
	TotalDiskHits     int64 `json:"total_disk_hits,omitempty"`
	CachedSnapshots   int   `json:"cached_snapshots"`
	SnapshotBytes     int64 `json:"snapshot_bytes"`
	DiskSnapshots     int   `json:"disk_snapshots,omitempty"`
	DiskSnapshotBytes int64 `json:"disk_snapshot_bytes,omitempty"`
	CachedHeights     int   `json:"cached_heights"`
	WebContentPIDs    []int `json:"web_content_pids,omitempty"`
	GPUPIDs           []int `json:"gpu_pids,omitempty"`
}

type htmlHeightKey struct {
	htmlHash    [32]byte
	widthBucket int
}

type htmlSnapshotKey struct {
	htmlHash    [32]byte
	widthBucket int
	dark        bool
	surface     theme.SurfacePreset
	themeSig    string
	scalePct    int
}

type htmlSnapshotEntry struct {
	bitmap    *ui.Bitmap
	byteSize  int64
	lastUsed  uint64
	heightDIP float32
	radii     [4]float32
	persisted bool
	noteID    string
}

type htmlHashCacheEntry struct {
	lastRawHTML string
	hash        [32]byte
	lastUsed    uint64
}

type htmlActiveOverflowHash struct {
	slotKey   string
	rawHTML   string
	hash      [32]byte
	lastFrame uint64
}

type cachedThemeSignature struct {
	valid bool
	tok   HTMLThemeTokens
	sig   string
}

// SharedHTMLPoolResources coordinates process-wide resources shared across desktop windows'
// HTMLBlockPool instances: a single lazy ephemeral mygo.Session, a global decoded RGBA snapshot
// LRU capped at DefaultMaxCachedHTMLSnapshotBytes (128 MiB by default), a reusable workspace
// htmlSnapshotDiskStore (read/write only for pools with UseSharedDiskStore enabled), and a
// global 250ms snapshot capture stagger gate so multiple windows never issue concurrent
// WKWebView GPU readbacks simultaneously.
//
// Lock ordering: HTMLBlockPool.mu may acquire SharedHTMLPoolResources.mu, diskMu, or gateMu
// as leaf locks; SharedHTMLPoolResources never calls back into HTMLBlockPool or nests its
// own mutexes.
type SharedHTMLPoolResources struct {
	mu               sync.Mutex
	closed           bool
	session          *mygo.Session
	maxSnapshots     int
	maxSnapshotBytes int64
	snapSeq          uint64
	snapshotBytes    int64
	snapshots        map[htmlSnapshotKey]*htmlSnapshotEntry

	diskMu      sync.Mutex
	diskClosed  bool
	diskDir     string
	diskEpoch   uint64
	diskStore   *htmlSnapshotDiskStore
	diskLoaded  bool
	diskLoadCh  chan struct{}
	diskHeights map[htmlHeightKey]float32
	diskRadii   map[htmlHeightKey][4]float32
	diskCount   int
	diskWG      sync.WaitGroup

	gateMu         sync.Mutex
	snapshotBusy   bool
	lastSnapshotAt time.Time
}

// NewSharedHTMLPoolResources creates a process-wide shared resource coordinator capped at
// DefaultMaxCachedHTMLSnapshotBytes (128 MiB) unless a positive maxSnapshotBytes override is supplied.
func NewSharedHTMLPoolResources(maxSnapshotBytes ...int64) *SharedHTMLPoolResources {
	budget := DefaultMaxCachedHTMLSnapshotBytes
	if len(maxSnapshotBytes) > 0 && maxSnapshotBytes[0] > 0 {
		budget = maxSnapshotBytes[0]
	}
	return &SharedHTMLPoolResources{
		maxSnapshots:     defaultSharedMaxCachedHTMLSnapshots,
		maxSnapshotBytes: budget,
		snapshots:        make(map[htmlSnapshotKey]*htmlSnapshotEntry),
	}
}

func (s *SharedHTMLPoolResources) getOrCreateSession() *mygo.Session {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.session == nil {
		s.session = mygo.NewEphemeralSession()
	}
	return s.session
}

func (s *SharedHTMLPoolResources) getSnapshot(sKey htmlSnapshotKey, touch bool) (htmlSnapshotEntry, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return htmlSnapshotEntry{}, false
	}
	e, ok := s.snapshots[sKey]
	if !ok || e == nil {
		return htmlSnapshotEntry{}, false
	}
	if touch {
		s.snapSeq++
		e.lastUsed = s.snapSeq
	}
	return *e, true
}

func findNearestSnapshotInMap(m map[htmlSnapshotKey]*htmlSnapshotEntry, htmlHash [32]byte, widthBucket int, dark bool, surface theme.SurfacePreset, themeSig string) (htmlSnapshotEntry, bool) {
	var (
		best     htmlSnapshotEntry
		found    bool
		bestDiff int
	)
	for k, e := range m {
		if e == nil || e.bitmap == nil {
			continue
		}
		if k.htmlHash != htmlHash || k.dark != dark || k.surface != surface || k.themeSig != themeSig {
			continue
		}
		diff := k.widthBucket - widthBucket
		if diff < 0 {
			diff = -diff
		}
		if !found || diff < bestDiff || (diff == bestDiff && e.lastUsed > best.lastUsed) {
			best = *e
			bestDiff = diff
			found = true
		}
	}
	return best, found
}

func (s *SharedHTMLPoolResources) findNearestSnapshot(htmlHash [32]byte, widthBucket int, dark bool, surface theme.SurfacePreset, themeSig string) (htmlSnapshotEntry, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return htmlSnapshotEntry{}, false
	}
	return findNearestSnapshotInMap(s.snapshots, htmlHash, widthBucket, dark, surface, themeSig)
}

func (s *SharedHTMLPoolResources) storeSnapshot(sKey htmlSnapshotKey, entry *htmlSnapshotEntry) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return false
	}
	return putSnapshotMapEntry(s.snapshots, &s.snapSeq, &s.snapshotBytes, s.maxSnapshots, s.maxSnapshotBytes, sKey, entry)
}

func (s *SharedHTMLPoolResources) evictNotes(dropSet map[string]struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	evictSnapshotNotesFromMap(s.snapshots, &s.snapshotBytes, dropSet)
}

func (s *SharedHTMLPoolResources) clearMemoryOnlySnapshots() {
	s.mu.Lock()
	defer s.mu.Unlock()
	clearMemoryOnlySnapshotsFromMap(s.snapshots, &s.snapshotBytes)
}

func (s *SharedHTMLPoolResources) clearSnapshots() {
	s.mu.Lock()
	clear(s.snapshots)
	s.snapshotBytes = 0
	s.mu.Unlock()
}

func (s *SharedHTMLPoolResources) snapshotStats() (count int, totalBytes int64) {
	s.mu.Lock()
	count = len(s.snapshots)
	totalBytes = s.snapshotBytes
	s.mu.Unlock()
	return count, totalBytes
}

func (s *SharedHTMLPoolResources) currentDiskStore() (*htmlSnapshotDiskStore, uint64) {
	s.diskMu.Lock()
	store := s.diskStore
	epoch := s.diskEpoch
	s.diskMu.Unlock()
	return store, epoch
}

func (s *SharedHTMLPoolResources) isDiskLoaded() bool {
	if s == nil {
		return false
	}
	s.diskMu.Lock()
	loaded := s.diskLoaded && s.diskStore != nil
	s.diskMu.Unlock()
	return loaded
}

func (s *SharedHTMLPoolResources) diskLoadState() (store *htmlSnapshotDiskStore, epoch uint64, ch chan struct{}, loaded bool, heights map[htmlHeightKey]float32, radii map[htmlHeightKey][4]float32, count int) {
	s.diskMu.Lock()
	store = s.diskStore
	epoch = s.diskEpoch
	ch = s.diskLoadCh
	loaded = s.diskLoaded
	heights = s.diskHeights
	radii = s.diskRadii
	count = s.diskCount
	s.diskMu.Unlock()
	return store, epoch, ch, loaded, heights, radii, count
}

func (s *SharedHTMLPoolResources) setDiskCacheDir(dir string, cfg htmlDiskStoreConfig) (switched bool) {
	trimmed := strings.TrimSpace(dir)
	cleanDir := ""
	if trimmed != "" {
		cleanDir = filepath.Clean(trimmed)
	}
	s.diskMu.Lock()
	if s.diskClosed || cleanDir == s.diskDir {
		s.diskMu.Unlock()
		return false
	}
	s.diskDir = cleanDir
	s.diskEpoch++
	epoch := s.diskEpoch
	prev := s.diskStore
	s.diskStore = nil
	s.diskLoaded = false
	s.diskLoadCh = nil
	s.diskHeights = nil
	s.diskRadii = nil
	s.diskCount = 0
	var next *htmlSnapshotDiskStore
	var ch chan struct{}
	if cleanDir != "" {
		next = newHTMLSnapshotDiskStore(cleanDir, cfg)
		ch = make(chan struct{})
		s.diskStore = next
		s.diskLoadCh = ch
		s.diskWG.Add(1)
	}
	if prev != nil {
		s.diskWG.Add(1)
	}
	s.diskMu.Unlock()

	s.clearSnapshots()

	if prev != nil {
		go func() {
			defer s.diskWG.Done()
			prev.Close()
		}()
	}
	if next != nil {
		go func() {
			defer s.diskWG.Done()
			defer close(ch)
			heights, radii, count := next.Load(time.Now())
			s.diskMu.Lock()
			if !s.diskClosed && s.diskEpoch == epoch && s.diskStore == next {
				s.diskHeights = heights
				s.diskRadii = radii
				s.diskCount = count
				s.diskLoaded = true
			}
			s.diskMu.Unlock()
		}()
	}
	return true
}

func (s *SharedHTMLPoolResources) clearDiskCache() {
	s.diskMu.Lock()
	s.diskEpoch++
	s.diskHeights = nil
	s.diskRadii = nil
	s.diskCount = 0
	store := s.diskStore
	s.diskMu.Unlock()
	s.clearSnapshots()
	if store != nil {
		store.Clear()
	}
}

func (s *SharedHTMLPoolResources) tryAcquireSnapshot(now time.Time) (bool, time.Duration) {
	s.gateMu.Lock()
	defer s.gateMu.Unlock()
	if s.snapshotBusy {
		return false, htmlSnapshotStagger
	}
	if !s.lastSnapshotAt.IsZero() {
		if elapsed := now.Sub(s.lastSnapshotAt); elapsed < htmlSnapshotStagger {
			return false, htmlSnapshotStagger - elapsed
		}
	}
	s.snapshotBusy = true
	return true, 0
}

func (s *SharedHTMLPoolResources) releaseSnapshot(now time.Time) {
	s.gateMu.Lock()
	s.snapshotBusy = false
	s.lastSnapshotAt = now
	s.gateMu.Unlock()
}

// Close releases all cached global RGBA bitmaps and flushes/closes the shared disk snapshot store.
// Should be called during process shutdown after individual window HTMLBlockPools have closed.
func (s *SharedHTMLPoolResources) Close() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.closed = true
	clear(s.snapshots)
	s.snapshotBytes = 0
	s.mu.Unlock()

	s.diskMu.Lock()
	s.diskClosed = true
	s.diskEpoch++
	store := s.diskStore
	s.diskStore = nil
	s.diskLoaded = false
	s.diskHeights = nil
	s.diskRadii = nil
	s.diskCount = 0
	s.diskMu.Unlock()

	s.diskWG.Wait()
	if store != nil {
		store.Close()
	}
}

type htmlLiveSlot struct {
	slotKey            string
	wv                 *mygo.WebView
	lastRawHTML        string
	lastStateJSON      string
	lastHashSrc        string
	onSetState         func(nextStateJSON string)
	htmlHash           [32]byte
	widthBucket        int
	dark               bool
	surface            theme.SurfacePreset
	themeSig           string
	scalePct           int
	gen                uint64
	lastFrame          uint64
	lastUsedAt         time.Time
	captureTimer       *time.Timer
	captureSeq         uint64
	capturePending     bool
	revealTimer        *time.Timer
	revealSeq          uint64
	ready              bool
	measured           bool
	painted            bool
	loadFinished       bool
	loadFailed         bool
	hasPriorContent    bool
	hasFallbackOnMount bool
	pendingLoads       int
	metaInit           bool
	isDynamic          bool
	persistable        bool
	diskKey            htmlSnapshotDiskKey
	diskKeyID          string
	snapshotFreshSet   bool
	snapshotFreshKey   htmlSnapshotKey
	snapshotFreshH     float32
	snapshotFreshEpoch uint64
}

// HTMLBlockPool manages on-demand, sandboxed, LRU-bounded mygo.WebView instances for a single window.
// When viewing plain Markdown notes with 0 htmlBlocks, it allocates zero WebViews and zero Sessions.
type HTMLBlockPool struct {
	win        *mygo.Window
	invalidate func()
	cfg        HTMLPoolConfig
	shared     *SharedHTMLPoolResources
	nowFn      func() time.Time

	displayScalePct atomic.Int32
	diskDecodeSem   chan struct{}
	diskWG          sync.WaitGroup
	bgWG            sync.WaitGroup

	mu                   sync.Mutex
	closed               bool
	bridge               HTMLBridgeCallbacks
	cacheEpoch           uint64
	diskLoadEpoch        uint64
	diskStore            *htmlSnapshotDiskStore
	diskLoadPending      map[htmlSnapshotKey]struct{}
	session              *mygo.Session
	spare                *htmlLiveSlot
	prewarmTimer         *time.Timer
	prewarmInFlight      bool
	frameGen             uint64
	frameRendered        int
	frameNewWebViews     int
	nextDocGen           uint64
	hashSeq              uint64
	hashCacheBytes       int64
	activeOverflowHashes []htmlActiveOverflowHash
	themeSigCache        [2]cachedThemeSignature
	heightSeq            uint64
	heightUsed           map[htmlHeightKey]uint64
	radiiSeq             uint64
	radiiUsed            map[htmlHeightKey]uint64
	snapSeq              uint64
	snapshotBytes        int64
	snapshotBusy         bool
	snapshotOnlyMiss     bool
	lastSnapshotAt       time.Time
	promotedSlot         string
	slots                map[string]*htmlLiveSlot
	deferredSlots        map[string]uint64
	hashCache            map[string]htmlHashCacheEntry
	heights              map[htmlHeightKey]float32
	radii                map[htmlHeightKey][4]float32
	snapshots            map[htmlSnapshotKey]*htmlSnapshotEntry
	idleTimer            *time.Timer
	warmTimer            *time.Timer
	totalCreated         int64
	totalRecycled        int64
	totalDestroyed       int64
	totalEvictions       int64
	totalPrewarmHits     int64
	totalDiskHits        int64
}

// NewHTMLBlockPool constructs a lazy, zero-overhead HTMLBlockPool bound to win.
func NewHTMLBlockPool(win *mygo.Window, invalidate func(), cfgs ...HTMLPoolConfig) *HTMLBlockPool {
	cfg := HTMLPoolConfig{
		MaxLiveWebViews:        DefaultMaxLiveHTMLWebViews,
		MaxCachedSnapshots:     DefaultMaxCachedHTMLSnapshots,
		MaxCachedSnapshotBytes: DefaultMaxCachedHTMLSnapshotBytes,
		MaxCachedHashes:        DefaultMaxCachedHTMLHashes,
		MaxCachedHashBytes:     DefaultMaxCachedHTMLHashBytes,
		IdleReclaimDelay:       DefaultHTMLIdleReclaimDelay,
		MaxNewWebViewsPerFrame: DefaultMaxNewHTMLWebViewsPerFrame,
		SnapshotDelay:          DefaultHTMLSnapshotDelay,
	}
	if len(cfgs) > 0 {
		c := cfgs[0]
		if c.MaxLiveWebViews > 0 {
			cfg.MaxLiveWebViews = c.MaxLiveWebViews
		}
		if c.MaxCachedSnapshots > 0 {
			cfg.MaxCachedSnapshots = c.MaxCachedSnapshots
		}
		if c.MaxCachedSnapshotBytes > 0 {
			cfg.MaxCachedSnapshotBytes = c.MaxCachedSnapshotBytes
		}
		if c.MaxCachedHashes > 0 {
			cfg.MaxCachedHashes = c.MaxCachedHashes
		}
		if c.MaxCachedHashBytes > 0 {
			cfg.MaxCachedHashBytes = c.MaxCachedHashBytes
		}
		if c.IdleReclaimDelay > 0 {
			cfg.IdleReclaimDelay = c.IdleReclaimDelay
		}
		if c.MaxNewWebViewsPerFrame > 0 {
			cfg.MaxNewWebViewsPerFrame = c.MaxNewWebViewsPerFrame
		}
		if c.SnapshotDelay > 0 {
			cfg.SnapshotDelay = c.SnapshotDelay
		}
		cfg.SyncCreate = c.SyncCreate
		cfg.SharedResources = c.SharedResources
		cfg.UseSharedDiskStore = c.UseSharedDiskStore
		cfg.DiskCacheDir = strings.TrimSpace(c.DiskCacheDir)
		if c.MaxDiskSnapshots > 0 {
			cfg.MaxDiskSnapshots = c.MaxDiskSnapshots
		}
		if c.MaxDiskSnapshotBytes > 0 {
			cfg.MaxDiskSnapshotBytes = c.MaxDiskSnapshotBytes
		}
		if c.DiskSnapshotTTL > 0 {
			cfg.DiskSnapshotTTL = c.DiskSnapshotTTL
		}
		cfg.ShouldPersistSlot = c.ShouldPersistSlot
		cfg.IsWindowVisible = c.IsWindowVisible
		cfg.OnDiskLoaded = c.OnDiskLoaded
		cfg.TopGlassGuardDIP = c.TopGlassGuardDIP
		cfg.IsGlassOverlayActive = c.IsGlassOverlayActive
		cfg.BridgeCallbacks = c.BridgeCallbacks
	}
	if cfg.TopGlassGuardDIP == 0 {
		cfg.TopGlassGuardDIP = DefaultTopGlassGuardDIP
	}
	p := &HTMLBlockPool{
		win:             win,
		invalidate:      invalidate,
		cfg:             cfg,
		bridge:          cfg.BridgeCallbacks,
		shared:          cfg.SharedResources,
		diskDecodeSem:   make(chan struct{}, htmlDiskDecodeWorkers),
		diskLoadPending: make(map[htmlSnapshotKey]struct{}),
		slots:           make(map[string]*htmlLiveSlot),
		deferredSlots:   make(map[string]uint64),
		hashCache:       make(map[string]htmlHashCacheEntry),
		heights:         make(map[htmlHeightKey]float32),
		heightUsed:      make(map[htmlHeightKey]uint64),
		radii:           make(map[htmlHeightKey][4]float32),
		radiiUsed:       make(map[htmlHeightKey]uint64),
		snapshots:       make(map[htmlSnapshotKey]*htmlSnapshotEntry),
	}
	p.displayScalePct.Store(int32(normalizeScalePct(0)))
	if p.shared != nil && cfg.UseSharedDiskStore {
		if cfg.DiskCacheDir != "" {
			p.shared.setDiskCacheDir(cfg.DiskCacheDir, p.diskStoreConfig())
		}
		p.syncSharedDiskStoreAsync()
	} else if cfg.DiskCacheDir != "" {
		p.attachDiskStoreAsync(cfg.DiskCacheDir)
	}
	return p
}

func (p *HTMLBlockPool) now() time.Time {
	if p != nil && p.nowFn != nil {
		return p.nowFn()
	}
	return time.Now()
}

func (p *HTMLBlockPool) isClosed() bool {
	p.mu.Lock()
	closed := p.closed
	p.mu.Unlock()
	return closed
}

func (p *HTMLBlockPool) tryEnterBgLocked() bool {
	if p.closed {
		return false
	}
	p.bgWG.Add(1)
	return true
}

func (p *HTMLBlockPool) diskStoreConfig() htmlDiskStoreConfig {
	return htmlDiskStoreConfig{
		MaxEntries: p.cfg.MaxDiskSnapshots,
		MaxBytes:   p.cfg.MaxDiskSnapshotBytes,
		TTL:        p.cfg.DiskSnapshotTTL,
	}
}

func (p *HTMLBlockPool) getOrCreateSessionLocked() *mygo.Session {
	if p.shared != nil {
		return p.shared.getOrCreateSession()
	}
	if p.session == nil {
		p.session = mygo.NewEphemeralSession()
	}
	return p.session
}

func (p *HTMLBlockPool) activeDiskStoreLocked() (*htmlSnapshotDiskStore, uint64) {
	if p.shared != nil {
		if !p.cfg.UseSharedDiskStore {
			return nil, p.cacheEpoch
		}
		return p.shared.currentDiskStore()
	}
	return p.diskStore, p.cacheEpoch
}

func (p *HTMLBlockPool) themeSignatureLocked(tok HTMLThemeTokens) string {
	idx := 0
	if tok.Dark {
		idx = 1
	}
	if entry := p.themeSigCache[idx]; entry.valid && entry.tok == tok {
		return entry.sig
	}
	sig := htmlThemeSignature(tok)
	p.themeSigCache[idx] = cachedThemeSignature{valid: true, tok: tok, sig: sig}
	return sig
}

func (p *HTMLBlockPool) getHeightLocked(k htmlHeightKey) (float32, bool) {
	h, ok := p.heights[k]
	if ok {
		if p.heightUsed == nil {
			p.heightUsed = make(map[htmlHeightKey]uint64, len(p.heights))
		}
		p.heightSeq++
		p.heightUsed[k] = p.heightSeq
	}
	return h, ok
}

func (p *HTMLBlockPool) setHeightLocked(k htmlHeightKey, h float32) {
	if p.heights == nil {
		p.heights = make(map[htmlHeightKey]float32)
	}
	if p.heightUsed == nil {
		p.heightUsed = make(map[htmlHeightKey]uint64)
	}
	if _, exists := p.heights[k]; !exists {
		for len(p.heights) >= maxCachedHTMLGeometryEntries {
			var oldestKey htmlHeightKey
			var oldestSeq uint64 = math.MaxUint64
			found := false
			for cand := range p.heights {
				seq := p.heightUsed[cand]
				if !found || seq < oldestSeq {
					oldestKey = cand
					oldestSeq = seq
					found = true
				}
			}
			if !found {
				break
			}
			delete(p.heights, oldestKey)
			delete(p.heightUsed, oldestKey)
		}
	}
	p.heights[k] = h
	p.heightSeq++
	p.heightUsed[k] = p.heightSeq
}

func (p *HTMLBlockPool) clearHeightsLocked() {
	clear(p.heights)
	clear(p.heightUsed)
	p.heightSeq = 0
}

func (p *HTMLBlockPool) getRadiiLocked(k htmlHeightKey) ([4]float32, bool) {
	r, ok := p.radii[k]
	if ok {
		if p.radiiUsed == nil {
			p.radiiUsed = make(map[htmlHeightKey]uint64, len(p.radii))
		}
		p.radiiSeq++
		p.radiiUsed[k] = p.radiiSeq
	}
	return r, ok
}

func (p *HTMLBlockPool) setRadiiLocked(k htmlHeightKey, r [4]float32) {
	if !hasAnyCornerRadius(r) {
		delete(p.radii, k)
		delete(p.radiiUsed, k)
		return
	}
	if p.radii == nil {
		p.radii = make(map[htmlHeightKey][4]float32)
	}
	if p.radiiUsed == nil {
		p.radiiUsed = make(map[htmlHeightKey]uint64)
	}
	if _, exists := p.radii[k]; !exists {
		for len(p.radii) >= maxCachedHTMLGeometryEntries {
			var oldestKey htmlHeightKey
			var oldestSeq uint64 = math.MaxUint64
			found := false
			for cand := range p.radii {
				seq := p.radiiUsed[cand]
				if !found || seq < oldestSeq {
					oldestKey = cand
					oldestSeq = seq
					found = true
				}
			}
			if !found {
				break
			}
			delete(p.radii, oldestKey)
			delete(p.radiiUsed, oldestKey)
		}
	}
	p.radii[k] = r
	p.radiiSeq++
	p.radiiUsed[k] = p.radiiSeq
}

func (p *HTMLBlockPool) clearRadiiLocked() {
	clear(p.radii)
	clear(p.radiiUsed)
	p.radiiSeq = 0
}

func (p *HTMLBlockPool) seedGeometryLocked(heights map[htmlHeightKey]float32, radii map[htmlHeightKey][4]float32) bool {
	seeded := false
	for hk, hv := range heights {
		if existing, ok := p.heights[hk]; !ok || existing < htmlMinHeightDIP {
			if len(p.heights) >= maxCachedHTMLGeometryEntries {
				break
			}
			p.setHeightLocked(hk, hv)
			seeded = true
		}
	}
	for hk, rv := range radii {
		if _, ok := p.radii[hk]; !ok && hasAnyCornerRadius(rv) {
			if len(p.radii) >= maxCachedHTMLGeometryEntries {
				break
			}
			p.setRadiiLocked(hk, rv)
			seeded = true
		}
	}
	return seeded
}

func (p *HTMLBlockPool) syncSharedDiskStoreAsync() {
	if p.shared == nil || !p.cfg.UseSharedDiskStore {
		return
	}
	store, epoch, ch, loaded, heights, radii, count := p.shared.diskLoadState()
	if store == nil {
		return
	}
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	onLoaded := p.cfg.OnDiskLoaded
	inv := p.invalidate
	if loaded {
		seeded := p.seedGeometryLocked(heights, radii)
		needInv := seeded && p.frameRendered > 0
		spawnNotify := (onLoaded != nil) || (needInv && inv != nil)
		if spawnNotify {
			p.diskWG.Add(1)
		}
		p.mu.Unlock()
		if spawnNotify {
			go func() {
				defer p.diskWG.Done()
				if p.isClosed() {
					return
				}
				curStore, curEpoch := p.shared.currentDiskStore()
				if curStore != store || curEpoch != epoch {
					return
				}
				if onLoaded != nil {
					onLoaded(count)
				}
				if needInv && inv != nil {
					inv()
				}
			}()
		}
		return
	}
	if ch == nil {
		p.mu.Unlock()
		return
	}
	p.diskWG.Add(1)
	p.mu.Unlock()

	go func() {
		defer p.diskWG.Done()
		<-ch
		curStore, curEpoch, _, curLoaded, hMap, rMap, entryCount := p.shared.diskLoadState()
		if !curLoaded || curStore != store || curEpoch != epoch {
			return
		}
		p.mu.Lock()
		active := !p.closed
		seeded := false
		if active {
			seeded = p.seedGeometryLocked(hMap, rMap)
		}
		needInv := active && seeded && p.frameRendered > 0
		p.mu.Unlock()

		if active && onLoaded != nil {
			onLoaded(entryCount)
		}
		if needInv && inv != nil {
			inv()
		}
	}()
}

func (p *HTMLBlockPool) attachDiskStoreAsync(dir string) {
	store := newHTMLSnapshotDiskStore(dir, p.diskStoreConfig())
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.cacheEpoch++
	epoch := p.cacheEpoch
	prev := p.diskStore
	p.diskStore = store
	clear(p.diskLoadPending)
	onLoaded := p.cfg.OnDiskLoaded
	inv := p.invalidate
	p.diskWG.Add(1)
	p.mu.Unlock()

	if prev != nil {
		prev.Close()
	}

	go func() {
		defer p.diskWG.Done()
		heights, radii, count := store.Load(p.now())
		p.mu.Lock()
		active := !p.closed && p.cacheEpoch == epoch && p.diskStore == store
		seeded := false
		if active {
			seeded = p.seedGeometryLocked(heights, radii)
		}
		needInv := active && seeded && p.frameRendered > 0
		p.mu.Unlock()

		if active && onLoaded != nil {
			onLoaded(count)
		}
		if needInv && inv != nil {
			inv()
		}
	}()
}

// SetDiskCacheDir rebinds the pool's workspace-scoped disk snapshot store (e.g. on live workspace
// switch), flushing the prior store and clearing in-memory snapshots/heights so workspaces never mix.
func (p *HTMLBlockPool) SetDiskCacheDir(dir string) {
	if p == nil {
		return
	}
	trimmed := strings.TrimSpace(dir)
	if p.shared != nil && p.cfg.UseSharedDiskStore {
		p.mu.Lock()
		if p.closed {
			p.mu.Unlock()
			return
		}
		diskCfg := p.diskStoreConfig()
		p.mu.Unlock()

		if !p.shared.setDiskCacheDir(trimmed, diskCfg) {
			return
		}
		p.mu.Lock()
		if p.closed {
			p.mu.Unlock()
			return
		}
		p.cfg.DiskCacheDir = trimmed
		p.clearHeightsLocked()
		p.clearRadiiLocked()
		p.clearActiveOverflowHashesLocked()
		clear(p.diskLoadPending)
		p.cacheEpoch++
		p.mu.Unlock()
		if trimmed != "" {
			p.syncSharedDiskStoreAsync()
		}
		return
	}
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	curDir := ""
	if p.diskStore != nil {
		curDir = p.diskStore.Dir()
	}
	if (trimmed == "" && curDir == "") || (trimmed != "" && curDir != "" && curDir == filepath.Clean(trimmed)) {
		p.mu.Unlock()
		return
	}
	p.cfg.DiskCacheDir = trimmed
	clear(p.snapshots)
	p.snapshotBytes = 0
	p.clearHeightsLocked()
	p.clearRadiiLocked()
	p.clearActiveOverflowHashesLocked()
	clear(p.diskLoadPending)
	p.cacheEpoch++
	prev := p.diskStore
	p.diskStore = nil
	if prev != nil {
		p.diskWG.Add(1)
	}
	p.mu.Unlock()

	if prev != nil {
		go func() {
			defer p.diskWG.Done()
			prev.Close()
		}()
	}
	if trimmed != "" {
		p.attachDiskStoreAsync(trimmed)
	}
}

// ReconcileVisibleNotes asynchronously deletes any on-disk snapshot associated with a noteID no
// longer in visible (hidden, trashed, or permanently deleted notes — including via CLI/MCP/Sync).
func (p *HTMLBlockPool) ReconcileVisibleNotes(visible map[string]struct{}) {
	if p == nil {
		return
	}
	p.mu.Lock()
	store, _ := p.activeDiskStoreLocked()
	if p.closed || store == nil {
		p.mu.Unlock()
		return
	}
	p.diskWG.Add(1)
	p.mu.Unlock()
	go func() {
		defer p.diskWG.Done()
		store.ReconcileVisibleNotes(visible)
	}()
}

// EvictNotes immediately drops in-memory snapshots/live slots and on-disk snapshots belonging to
// noteIDs (e.g. when a note is hidden or permanently deleted).
func (p *HTMLBlockPool) EvictNotes(noteIDs ...string) {
	if p == nil || len(noteIDs) == 0 {
		return
	}
	dropSet := make(map[string]struct{}, len(noteIDs))
	for _, id := range noteIDs {
		if id != "" {
			dropSet[id] = struct{}{}
		}
	}
	if len(dropSet) == 0 {
		return
	}
	var toDestroy []*htmlLiveSlot
	p.mu.Lock()
	for k, sl := range p.slots {
		nid := slotKeyRawNoteID(k)
		if _, hit := dropSet[nid]; hit {
			stopSlotTimersLocked(sl)
			delete(p.slots, k)
			toDestroy = append(toDestroy, sl)
		}
	}
	if p.shared != nil {
		p.shared.evictNotes(dropSet)
	} else {
		evictSnapshotNotesFromMap(p.snapshots, &p.snapshotBytes, dropSet)
	}
	store, _ := p.activeDiskStoreLocked()
	deleteDisk := !p.closed && store != nil
	if deleteDisk {
		p.diskWG.Add(1)
	}
	p.totalDestroyed += int64(len(toDestroy))
	p.mu.Unlock()

	for _, sl := range toDestroy {
		if sl.wv != nil && !sl.wv.IsDestroyed() {
			sl.wv.Destroy()
		}
	}
	if deleteDisk {
		idsCopy := append([]string(nil), noteIDs...)
		go func() {
			defer p.diskWG.Done()
			store.DeleteNotes(idsCopy...)
		}()
	}
}

// ClearMemoryOnlySnapshots evicts all non-persisted in-memory snapshot bitmaps (e.g. hidden notes
// when locking Hidden Space) while leaving normal persisted note snapshots intact.
func (p *HTMLBlockPool) ClearMemoryOnlySnapshots() {
	if p == nil {
		return
	}
	p.mu.Lock()
	if p.shared != nil {
		p.shared.clearMemoryOnlySnapshots()
	} else {
		clearMemoryOnlySnapshotsFromMap(p.snapshots, &p.snapshotBytes)
	}
	p.mu.Unlock()
}

// ClearDiskCache wipes both on-disk persisted snapshots and in-memory snapshot bitmaps.
func (p *HTMLBlockPool) ClearDiskCache() {
	if p == nil {
		return
	}
	p.mu.Lock()
	shared := p.shared
	useSharedDisk := p.cfg.UseSharedDiskStore
	if shared == nil {
		clear(p.snapshots)
		p.snapshotBytes = 0
	}
	clear(p.diskLoadPending)
	p.cacheEpoch++
	store := p.diskStore
	p.mu.Unlock()
	if shared != nil {
		if useSharedDisk {
			shared.clearDiskCache()
		} else {
			shared.clearSnapshots()
		}
		return
	}
	if store != nil {
		store.Clear()
	}
}

// SchedulePrewarm arms a single idle prewarm timer to spin up one hidden blank WKWebView so the
// WebKit helper process is already warm when the user opens their first htmlBlock note.
// Callers should invoke this only when the workspace is known to contain visible htmlBlocks so
// pure-Markdown users incur zero WebKit memory overhead.
func (p *HTMLBlockPool) SchedulePrewarm(delay ...time.Duration) {
	if p == nil || p.win == nil {
		return
	}
	wait := DefaultHTMLPrewarmDelay
	if len(delay) > 0 && delay[0] >= 0 {
		wait = delay[0]
	}
	p.mu.Lock()
	if p.closed || p.spare != nil || len(p.slots) > 0 || p.prewarmInFlight || p.prewarmTimer != nil {
		p.mu.Unlock()
		return
	}
	p.prewarmTimer = time.AfterFunc(wait, func() {
		p.runPrewarm()
	})
	p.mu.Unlock()
}

func (p *HTMLBlockPool) runPrewarm() {
	p.mu.Lock()
	p.prewarmTimer = nil
	if p.closed || p.win == nil || p.spare != nil || len(p.slots) > 0 || p.prewarmInFlight {
		p.mu.Unlock()
		return
	}
	if p.cfg.IsWindowVisible != nil && !p.cfg.IsWindowVisible() {
		p.mu.Unlock()
		return
	}
	p.prewarmInFlight = true
	sess := p.getOrCreateSessionLocked()
	win := p.win
	p.mu.Unlock()

	cleanupInFlight := func() {
		p.mu.Lock()
		p.prewarmInFlight = false
		p.mu.Unlock()
	}
	if win.IsDestroyed() {
		cleanupInFlight()
		return
	}
	dark := theme.Dark()
	curSurface := theme.Surface()
	tok := CurrentHTMLThemeTokens(dark)
	wv, err := win.NewWebView(mygo.WebViewOptions{
		BackgroundColor:   tok.PageBg,
		ScrollToContainer: true,
		Page: mygo.PageOptions{
			Untrusted:     true,
			Session:       sess,
			PreloadScript: htmlBlockPreloadJS,
		},
	})
	if err != nil || wv == nil {
		cleanupInFlight()
		return
	}

	spare := &htmlLiveSlot{
		wv:           wv,
		dark:         dark,
		surface:      curSurface,
		themeSig:     htmlThemeSignature(tok),
		scalePct:     int(p.displayScalePct.Load()),
		gen:          0, // sentinel: ignore title/snapshot callbacks until claimed for a real block
		pendingLoads: 1, // tracks the blank warm LoadHTML below
	}
	p.attachSecurityAndSizingHandlers(spare)

	p.mu.Lock()
	p.prewarmInFlight = false
	keep := !p.closed && p.spare == nil && len(p.slots) == 0 && (p.cfg.IsWindowVisible == nil || p.cfg.IsWindowVisible())
	if keep {
		now := p.now()
		spare.lastUsedAt = now
		p.spare = spare
		p.armIdleTimerLocked(now)
	}
	p.mu.Unlock()

	if !keep {
		if !wv.IsDestroyed() {
			wv.Destroy()
		}
		return
	}
	// Kick an empty navigation so macOS WebKit spawns & initializes WebContent/GPU helper processes now.
	wv.Page().LoadHTML("<!DOCTYPE html><html><head></head><body></body></html>", "")
}

func stopSlotTimersLocked(sl *htmlLiveSlot) {
	if sl == nil {
		return
	}
	if sl.captureTimer != nil {
		sl.captureTimer.Stop()
		sl.captureTimer = nil
	}
	sl.captureSeq++
	if sl.revealTimer != nil {
		sl.revealTimer.Stop()
		sl.revealTimer = nil
	}
	sl.revealSeq++
}

func (p *HTMLBlockPool) recordPainterScale(scale float32) {
	if p == nil || scale <= 0 {
		return
	}
	pct := int32(normalizeScalePct(scale))
	if p.displayScalePct.Load() != pct {
		p.displayScalePct.Store(pct)
	}
}

// BeginFrame resets per-frame usage tracking before the window's ui.View builds its tree.
func (p *HTMLBlockPool) BeginFrame() {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.frameGen++
	p.frameRendered = 0
	p.frameNewWebViews = 0
	p.snapshotOnlyMiss = false
	p.mu.Unlock()
}

func (p *HTMLBlockPool) isSpareIdleExpiredLocked(now time.Time) bool {
	if p == nil || p.spare == nil || p.spare.lastUsedAt.IsZero() {
		return false
	}
	return now.Sub(p.spare.lastUsedAt) >= DefaultHTMLSpareIdleReclaimDelay
}

func (p *HTMLBlockPool) armIdleTimerLocked(now time.Time) {
	if p.closed || p.idleTimer != nil {
		return
	}
	var delay time.Duration
	switch {
	case len(p.slots) > 0:
		delay = p.cfg.IdleReclaimDelay
	case p.spare != nil:
		if p.spare.lastUsedAt.IsZero() {
			p.spare.lastUsedAt = now
			delay = DefaultHTMLSpareIdleReclaimDelay
		} else {
			delay = DefaultHTMLSpareIdleReclaimDelay - now.Sub(p.spare.lastUsedAt)
			if delay < 0 {
				delay = 0
			}
		}
	default:
		return
	}
	p.idleTimer = time.AfterFunc(delay, func() {
		p.reclaimIfIdle()
	})
}

// EndFrame runs right after the window's ui.View completes a frame.
// Releases any oversized (>2 MiB) overflow hash references unseen during this frame, and
// when 0 htmlBlocks were rendered while live WebViews or an idle spare exist, reclaims an
// expired spare or arms the idle reclaim timer.
func (p *HTMLBlockPool) EndFrame() {
	if p == nil {
		return
	}
	var expiredSpare *htmlLiveSlot
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.pruneActiveOverflowHashesLocked()
	if p.frameRendered > 0 {
		if p.idleTimer != nil {
			p.idleTimer.Stop()
			p.idleTimer = nil
		}
		p.mu.Unlock()
		return
	}
	if len(p.deferredSlots) > 0 {
		clear(p.deferredSlots)
	}
	if p.warmTimer != nil {
		p.warmTimer.Stop()
		p.warmTimer = nil
	}
	if len(p.slots) == 0 && p.spare == nil {
		p.mu.Unlock()
		return
	}
	now := p.now()
	if len(p.slots) == 0 && p.spare != nil && p.isSpareIdleExpiredLocked(now) {
		expiredSpare = p.spare
		p.spare = nil
		stopSlotTimersLocked(expiredSpare)
		if p.idleTimer != nil {
			p.idleTimer.Stop()
			p.idleTimer = nil
		}
		p.totalDestroyed++
		p.mu.Unlock()
		if expiredSpare.wv != nil && !expiredSpare.wv.IsDestroyed() {
			expiredSpare.wv.Destroy()
		}
		return
	}
	p.armIdleTimerLocked(now)
	p.mu.Unlock()
}

func (p *HTMLBlockPool) reclaimIfIdle() {
	p.mu.Lock()
	p.idleTimer = nil
	if p.closed || p.frameRendered > 0 || (len(p.slots) == 0 && p.spare == nil) {
		p.mu.Unlock()
		return
	}
	if len(p.slots) == 0 && p.spare != nil {
		now := p.now()
		if !p.isSpareIdleExpiredLocked(now) {
			p.armIdleTimerLocked(now)
			p.mu.Unlock()
			return
		}
		spare := p.spare
		p.spare = nil
		stopSlotTimersLocked(spare)
		p.totalDestroyed++
		p.mu.Unlock()
		if spare.wv != nil && !spare.wv.IsDestroyed() {
			spare.wv.Destroy()
		}
		return
	}
	p.mu.Unlock()
	// Reclaim live WebViews while keeping bounded snapshot/height/hash caches intact
	// so navigating back shows cached visuals immediately (snapshots are cleared on Close).
	p.DestroyAllLive()
}

// CaptureSlotPNG captures a live PNG screenshot directly from the pooled WebView at slotKey.
// Must not be called synchronously inside a ui.View render pass.
func (p *HTMLBlockPool) CaptureSlotPNG(slotKey string) ([]byte, error) {
	if p == nil {
		return nil, fmt.Errorf("nil pool")
	}
	p.mu.Lock()
	sl := p.slots[slotKey]
	var wv *mygo.WebView
	if sl != nil {
		wv = sl.wv
	}
	p.mu.Unlock()
	if wv == nil || wv.IsDestroyed() {
		return nil, fmt.Errorf("slot %q has no live webview", slotKey)
	}
	return wv.CapturePage()
}

// DestroyAllLive immediately destroys all live WebViews (e.g. on idle timeout or window hide),
// returning WebKit helper process memory to zero while preserving lightweight height/snapshot caches.
func (p *HTMLBlockPool) DestroyAllLive() {
	if p == nil {
		return
	}
	p.mu.Lock()
	if p.idleTimer != nil {
		p.idleTimer.Stop()
		p.idleTimer = nil
	}
	if p.warmTimer != nil {
		p.warmTimer.Stop()
		p.warmTimer = nil
	}
	if p.prewarmTimer != nil {
		p.prewarmTimer.Stop()
		p.prewarmTimer = nil
	}
	clear(p.deferredSlots)
	p.clearActiveOverflowHashesLocked()
	toDestroy := make([]*htmlLiveSlot, 0, len(p.slots)+1)
	if p.spare != nil {
		stopSlotTimersLocked(p.spare)
		toDestroy = append(toDestroy, p.spare)
		p.spare = nil
	}
	for k, sl := range p.slots {
		stopSlotTimersLocked(sl)
		if !p.closed && sl.lastRawHTML != "" {
			hashSrc := sl.lastHashSrc
			if hashSrc == "" {
				hashSrc = htmlHashSource(sl.lastRawHTML, sl.lastStateJSON)
			}
			p.putHashCacheLocked(sl.slotKey, hashSrc, sl.htmlHash)
		}
		toDestroy = append(toDestroy, sl)
		delete(p.slots, k)
	}
	p.totalDestroyed += int64(len(toDestroy))
	p.mu.Unlock()

	for _, sl := range toDestroy {
		if sl.wv != nil && !sl.wv.IsDestroyed() {
			sl.wv.Destroy()
		}
	}
}

// Close permanently shuts down the pool and destroys all live WebViews and pool-local caches.
// When backed by SharedHTMLPoolResources, shared RGBA snapshots and the shared disk store remain
// intact for sibling windows and future reopens until SharedHTMLPoolResources.Close is called.
func (p *HTMLBlockPool) Close() {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.closed = true
	p.cacheEpoch++
	if p.shared == nil {
		clear(p.snapshots)
		p.snapshotBytes = 0
	}
	clear(p.diskLoadPending)
	p.clearHeightsLocked()
	p.clearRadiiLocked()
	clear(p.hashCache)
	p.hashCacheBytes = 0
	p.clearActiveOverflowHashesLocked()
	store := p.diskStore
	p.diskStore = nil
	hasWin := p.win != nil
	p.mu.Unlock()
	p.DestroyAllLive()
	if hasWin {
		bgDone := make(chan struct{})
		go func() {
			p.bgWG.Wait()
			close(bgDone)
		}()
		select {
		case <-bgDone:
		case <-time.After(150 * time.Millisecond):
			// Return promptly to the native UI runloop so any in-flight Eval/CapturePage
			// completion handler dispatched to the main thread can complete and exit cleanly.
		}
	} else {
		p.bgWG.Wait()
	}
	p.diskWG.Wait()
	if store != nil {
		store.Close()
	}
}

// Stats returns a point-in-time telemetry snapshot of WebView count, evictions, snapshot cache, and PIDs.
func (p *HTMLBlockPool) Stats() HTMLPoolStats {
	if p == nil {
		return HTMLPoolStats{}
	}
	p.mu.Lock()
	store, _ := p.activeDiskStoreLocked()
	snapCount, snapBytes := p.snapshotStatsLocked()
	st := HTMLPoolStats{
		LiveWebViews:      len(p.slots),
		MaxLiveWebViews:   p.cfg.MaxLiveWebViews,
		HasPrewarmedSpare: p.spare != nil,
		TotalCreated:      p.totalCreated,
		TotalRecycled:     p.totalRecycled,
		TotalDestroyed:    p.totalDestroyed,
		TotalEvictions:    p.totalEvictions,
		TotalPrewarmHits:  p.totalPrewarmHits,
		TotalDiskHits:     p.totalDiskHits,
		CachedSnapshots:   snapCount,
		SnapshotBytes:     snapBytes,
		CachedHeights:     len(p.heights),
	}
	webPIDSet := make(map[int]struct{})
	gpuPIDSet := make(map[int]struct{})
	for _, sl := range p.slots {
		if sl.wv == nil || sl.wv.IsDestroyed() {
			continue
		}
		if pid := sl.wv.Page().ProcessID(); pid > 0 {
			webPIDSet[pid] = struct{}{}
		}
		if gpid := sl.wv.Page().GPUProcessID(); gpid > 0 {
			gpuPIDSet[gpid] = struct{}{}
		}
	}
	p.mu.Unlock()
	if store != nil {
		st.DiskSnapshots, st.DiskSnapshotBytes = store.Stats()
	}
	for pid := range webPIDSet {
		st.WebContentPIDs = append(st.WebContentPIDs, pid)
	}
	for pid := range gpuPIDSet {
		st.GPUPIDs = append(st.GPUPIDs, pid)
	}
	sort.Ints(st.WebContentPIDs)
	sort.Ints(st.GPUPIDs)
	return st
}

func widthToBucket(w float32) int {
	if w <= 0 {
		return 740
	}
	// Quantize width into 32pt buckets so tiny resize jitters don't bust caches.
	b := int(math.Round(float64(w)/32.0)) * 32
	if b < 160 {
		b = 160
	}
	return b
}

// RenderBlock renders an htmlBlock at the current ui.Context slot using a live sandboxed
// mygo.WebView (up to MaxLiveWebViews per window) or a cached Retina snapshot bitmap for
// overflow blocks. Returns false if no live window is attached or an overflow block has no snapshot yet.
func (p *HTMLBlockPool) RenderBlock(c *ui.Context, slotKey, rawHTML string, width float32, dark bool) bool {
	return p.RenderBlockWithState(c, slotKey, rawHTML, "", width, dark, nil)
}

// LookupSnapshotBitmap returns the best cached 2x Retina bitmap for an htmlBlock's content hash
// in the active theme without allocating any native WebView. When a matching snapshot exists in
// the on-disk cache index but has not been decoded into RAM yet, it kicks off bounded background
// PNG decoding and invalidates the host window once ready (used by Home / Folder grid previews).
func (p *HTMLBlockPool) LookupSnapshotBitmap(htmlHash [32]byte, dark bool) *ui.Bitmap {
	if p == nil {
		return nil
	}
	curSurface := theme.Surface()
	tok := CurrentHTMLThemeTokens(dark)

	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil
	}
	themeSig := p.themeSignatureLocked(tok)
	// Prefer a standard document-width (~740pt) snapshot when multiple widths are cached.
	if snap, ok := p.findNearestSnapshotLocked(htmlHash, widthToBucket(740), dark, curSurface, themeSig); ok && snap.bitmap != nil {
		p.mu.Unlock()
		return snap.bitmap
	}
	if store, _ := p.activeDiskStoreLocked(); store != nil {
		if entry, ok := store.FindByHTMLHash(htmlHash, dark, curSurface, themeSig, p.now()); ok {
			sKey := htmlSnapshotKey{
				htmlHash:    htmlHash,
				widthBucket: entry.WidthBucket,
				dark:        entry.Dark,
				surface:     theme.SurfacePreset(entry.Surface),
				themeSig:    entry.ThemeSig,
				scalePct:    entry.ScalePct,
			}
			hKey := htmlHeightKey{htmlHash: htmlHash, widthBucket: entry.WidthBucket}
			p.maybeStartDiskSnapshotLoadLocked(sKey, hKey)
		}
	}
	p.mu.Unlock()
	return nil
}

// RenderBlockWithState renders an htmlBlock like RenderBlock while binding persisted per-block JSON
// state (`window.mote.getState()` / `window.mote.setState(...)`) and delivering state mutations via onSetState.
func (p *HTMLBlockPool) RenderBlockWithState(c *ui.Context, slotKey, rawHTML, stateJSON string, width float32, dark bool, onSetState func(nextStateJSON string)) bool {
	snapshotOnly := contracts.IsHTMLBlockSnapshotOnly(c, slotKey)
	if p == nil || c == nil || (!snapshotOnly && (p.win == nil || p.win.IsDestroyed())) {
		return false
	}
	if snapshotOnly && p.win != nil && p.win.IsDestroyed() {
		return false
	}

	canonState := canonicalHTMLState(stateJSON)
	hashSrc := htmlHashSource(rawHTML, canonState)
	wBucket := widthToBucket(width)
	curSurface := theme.Surface()
	tok := CurrentHTMLThemeTokens(dark)
	scalePct := int(p.displayScalePct.Load())
	if scalePct <= 0 {
		scalePct = normalizeScalePct(0)
	}

	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return false
	}
	themeSig := p.themeSignatureLocked(tok)
	p.frameRendered++
	curFrame := p.frameGen
	if p.idleTimer != nil {
		p.idleTimer.Stop()
		p.idleTimer = nil
	}
	if p.prewarmTimer != nil {
		p.prewarmTimer.Stop()
		p.prewarmTimer = nil
	}

	// Fast-path content hash reuse: avoid copying and SHA-256 hashing unchanged rawHTML every frame,
	// including overflow blocks that exceed MaxLiveWebViews.
	hash, ok := p.contentHashLocked(slotKey, hashSrc)
	if !ok {
		p.mu.Unlock()
		return false
	}
	hKey := htmlHeightKey{htmlHash: hash, widthBucket: wBucket}
	sKey := htmlSnapshotKey{
		htmlHash:    hash,
		widthBucket: wBucket,
		dark:        dark,
		surface:     curSurface,
		themeSig:    themeSig,
		scalePct:    scalePct,
	}

	// Single snapshot lookup (also reused for ready == true glass topbar guard & overlay painting).
	cachedSnap, hasCachedSnap := p.getSnapshotLocked(sKey, true)
	if !hasCachedSnap || cachedSnap.bitmap == nil {
		// Non-blocking O(1) disk index check: seeds exact height/radii immediately and starts
		// asynchronous background PNG decode on memory cache miss (0ms added to UI thread).
		p.maybeStartDiskSnapshotLoadLocked(sKey, hKey)
	}

	// Determine layout height (cached ResizeObserver/disk measurement or pure-Go initial estimate).
	h, hasH := p.getHeightLocked(hKey)
	if !hasH || h < htmlMinHeightDIP {
		p.mu.Unlock()
		est := float32(tiptap.SummarizeHTMLBlock(rawHTML).EstimatedHeight)
		if est < htmlMinHeightDIP {
			est = 80
		}
		h = est
		p.mu.Lock()
		if p.closed {
			p.mu.Unlock()
			return false
		}
		if existing, ok := p.getHeightLocked(hKey); !ok || existing < htmlMinHeightDIP {
			if !snapshotOnly {
				p.setHeightLocked(hKey, h)
			}
		} else {
			h = existing
			hasH = true
		}
		if !hasCachedSnap || cachedSnap.bitmap == nil {
			cachedSnap, hasCachedSnap = p.getSnapshotLocked(sKey, true)
		}
	}

	detectedRadii, _ := p.getRadiiLocked(hKey)
	const isDarwin = runtime.GOOS == "darwin"

	// Snapshot-only yield mode (e.g. background inline htmlBlocks beneath an open HTML/PDF
	// lightbox): paint the cached 2x Retina snapshot at exact height without mounting a native
	// OS WebView (OpHole), and keep any existing warm slot fresh without blocking lightbox capacity.
	if snapshotOnly {
		if existing, ok := p.slots[slotKey]; ok && existing != nil && existing.wv != nil && !existing.wv.IsDestroyed() {
			existing.lastUsedAt = p.now()
		}
		var fallbackBmp *ui.Bitmap
		snapH := h
		snapRadii := detectedRadii
		if hasCachedSnap && cachedSnap.bitmap != nil {
			fallbackBmp = cachedSnap.bitmap
			if cachedSnap.heightDIP >= htmlMinHeightDIP {
				snapH = cachedSnap.heightDIP
			}
			if !hasAnyCornerRadius(snapRadii) && hasAnyCornerRadius(cachedSnap.radii) {
				snapRadii = cachedSnap.radii
			}
		} else if nearSnap, ok := p.findNearestSnapshotLocked(hash, wBucket, dark, curSurface, themeSig); ok && nearSnap.bitmap != nil {
			fallbackBmp = nearSnap.bitmap
			if !hasH && nearSnap.heightDIP >= htmlMinHeightDIP {
				snapH = nearSnap.heightDIP
			}
			if !hasAnyCornerRadius(snapRadii) && hasAnyCornerRadius(nearSnap.radii) {
				snapRadii = nearSnap.radii
			}
		} else {
			p.snapshotOnlyMiss = true
		}
		displayRadii := safeWebViewCornerRadii(snapRadii, isDarwin)
		p.mu.Unlock()
		p.renderDeferredHTMLSlot(c, slotKey, snapH, fallbackBmp, displayRadii)
		return true
	}

	// 1. Existing live slot hit (direct slotKey, or adopt an idle same-note same-HTML slot whose
	// transient block ID rotated on SetDocument decode — instant 0ms hit with zero LoadHTML).
	sl, hit := p.slots[slotKey]
	if !hit || sl == nil || sl.wv == nil || sl.wv.IsDestroyed() {
		if adopted := p.adoptWarmSameHashSlotLocked(slotKey, hash, curFrame, isLiveMyGoWebView); adopted != nil {
			sl = adopted
			hit = true
		}
	}
	if hit && sl != nil && sl.wv != nil && !sl.wv.IsDestroyed() {
		sl.lastFrame = curFrame
		sl.lastUsedAt = p.now()
		sl.lastRawHTML = rawHTML
		sl.lastStateJSON = canonState
		sl.lastHashSrc = hashSrc
		sl.onSetState = onSetState
		needReload := sl.htmlHash != hash
		themeChanged := sl.dark != dark || sl.surface != curSurface || sl.themeSig != themeSig
		scaleChanged := sl.scalePct != scalePct
		needTheme := !needReload && themeChanged
		sl.widthBucket = wBucket
		sl.scalePct = scalePct
		var nextGen uint64
		if needReload {
			stopSlotTimersLocked(sl)
			p.nextDocGen++
			nextGen = p.nextDocGen
			sl.gen = nextGen
			sl.htmlHash = hash
			sl.dark = dark
			sl.surface = curSurface
			sl.themeSig = themeSig
			sl.ready = false
			sl.measured = false
			sl.painted = false
			sl.loadFinished = false
			sl.loadFailed = false
			sl.hasPriorContent = true
			sl.hasFallbackOnMount = false
			sl.pendingLoads++
			resetSlotCachedMetaLocked(sl)
		} else if needTheme {
			sl.dark = dark
			sl.surface = curSurface
			sl.themeSig = themeSig
			sl.diskKey = htmlSnapshotDiskKey{}
			sl.diskKeyID = ""
			sl.snapshotFreshSet = false
		} else if sl.ready && sl.measured && sl.painted && sl.loadFinished && !sl.loadFailed && (scaleChanged || (sl.captureTimer == nil && !sl.capturePending)) {
			_, curEpoch := p.activeDiskStoreLocked()
			freshHit := !scaleChanged && !sl.isDynamic && sl.snapshotFreshSet &&
				sl.snapshotFreshKey == sKey && sl.snapshotFreshEpoch == curEpoch &&
				hasCachedSnap && cachedSnap.bitmap != nil &&
				math.Abs(float64(sl.snapshotFreshH-h)) < 1.0
			if !freshHit {
				p.scheduleSnapshotLocked(sl)
			}
		}
		wv := sl.wv
		ready := sl.ready
		maskUntilReady := sl.hasPriorContent
		var fallbackBmp *ui.Bitmap
		fallbackRadii := detectedRadii
		if hasCachedSnap && cachedSnap.bitmap != nil {
			fallbackBmp = cachedSnap.bitmap
			if !ready {
				sl.hasFallbackOnMount = true
			}
			if !hasAnyCornerRadius(fallbackRadii) && hasAnyCornerRadius(cachedSnap.radii) {
				fallbackRadii = cachedSnap.radii
			}
		}
		p.mu.Unlock()

		if needReload {
			if themeChanged {
				_ = wv.SetBackgroundColor(tok.PageBg)
			}
			p.populateSlotLoadMeta(sl, nextGen, slotKey, rawHTML, sKey)
			doc := BuildSandboxedHTMLDocumentWithState(rawHTML, canonState, nextGen, tok)
			wv.Page().LoadHTML(doc, "")
		} else if needTheme {
			p.applyThemeAsync(sl, wv, dark, themeSig)
		}
		p.renderLiveHTMLSlot(c, slotKey, wv, h, ready, maskUntilReady, fallbackBmp, safeWebViewCornerRadii(fallbackRadii, isDarwin))
		return true
	}

	// 2. Pool capacity check: can we allocate or evict a stale slot?
	isPromoted := p.promotedSlot == slotKey
	var evictSlot *htmlLiveSlot
	if len(p.slots) >= p.cfg.MaxLiveWebViews {
		// Prefer evicting a slot not rendered in the current frame; if user explicitly clicked
		// to promote this block, evict the oldest non-promoted live slot.
		for _, cand := range p.slots {
			if cand.slotKey == p.promotedSlot {
				continue
			}
			if !isPromoted && cand.lastFrame == curFrame {
				continue
			}
			if evictSlot == nil || cand.lastUsedAt.Before(evictSlot.lastUsedAt) {
				evictSlot = cand
			}
		}
		if evictSlot == nil {
			// All live slots are actively displayed in this same frame: render cached snapshot if available.
			if hasCachedSnap && cachedSnap.bitmap != nil {
				bmp := cachedSnap.bitmap
				snapH := h
				if cachedSnap.heightDIP >= htmlMinHeightDIP {
					snapH = cachedSnap.heightDIP
				}
				snapRadii := detectedRadii
				if !hasAnyCornerRadius(snapRadii) && hasAnyCornerRadius(cachedSnap.radii) {
					snapRadii = cachedSnap.radii
				}
				displayRadii := safeWebViewCornerRadii(snapRadii, isDarwin)
				p.mu.Unlock()
				contracts.ReportHTMLBlockHeight(c, slotKey, snapH)
				box := ui.Box(c.Key("html-snap-" + slotKey)).
					FillWidth().
					Height(snapH).
					Draw(func(pt *ui.Painter, _ ui.Rect) { p.recordPainterScale(pt.Scale()) }).
					OnClick(func() {
						p.PromoteSlot(slotKey)
					})
				applyOptionalRadii(box, displayRadii)
				box.Children(func() {
					img := ui.Image(c, bmp).FillWidth().Height(snapH)
					applyOptionalRadii(img, displayRadii)
				})
				return true
			}
			p.mu.Unlock()
			return false
		}
		delete(p.slots, evictSlot.slotKey)
		if evictSlot.lastRawHTML != "" {
			evictSrc := evictSlot.lastHashSrc
			if evictSrc == "" {
				evictSrc = htmlHashSource(evictSlot.lastRawHTML, evictSlot.lastStateJSON)
			}
			p.putHashCacheLocked(evictSlot.slotKey, evictSrc, evictSlot.htmlHash)
		}
		stopSlotTimersLocked(evictSlot)
		p.totalEvictions++

		// Recycle warm WebView in place whenever it was not already mounted in this frame
		// (100% of note switches and scroll evictions) — avoids synchronous Destroy + NewWebView stalls.
		if evictSlot.lastFrame != curFrame && evictSlot.wv != nil && !evictSlot.wv.IsDestroyed() {
			if isPromoted {
				p.promotedSlot = ""
			}
			delete(p.deferredSlots, slotKey)
			themeChanged := evictSlot.dark != dark || evictSlot.surface != curSurface || evictSlot.themeSig != themeSig
			p.nextDocGen++
			gen := p.nextDocGen
			evictSlot.slotKey = slotKey
			evictSlot.lastRawHTML = rawHTML
			evictSlot.lastStateJSON = canonState
			evictSlot.lastHashSrc = hashSrc
			evictSlot.onSetState = onSetState
			evictSlot.htmlHash = hash
			evictSlot.widthBucket = wBucket
			evictSlot.dark = dark
			evictSlot.surface = curSurface
			evictSlot.themeSig = themeSig
			evictSlot.scalePct = scalePct
			evictSlot.gen = gen
			evictSlot.lastFrame = curFrame
			evictSlot.lastUsedAt = p.now()
			evictSlot.ready = false
			evictSlot.measured = false
			evictSlot.painted = false
			evictSlot.loadFinished = false
			evictSlot.loadFailed = false
			evictSlot.hasPriorContent = true
			evictSlot.hasFallbackOnMount = false
			evictSlot.pendingLoads++
			resetSlotCachedMetaLocked(evictSlot)
			p.slots[slotKey] = evictSlot
			p.totalRecycled++
			wv := evictSlot.wv
			var fallbackBmp *ui.Bitmap
			fallbackRadii := detectedRadii
			if hasCachedSnap && cachedSnap.bitmap != nil {
				fallbackBmp = cachedSnap.bitmap
				evictSlot.hasFallbackOnMount = true
				if !hasAnyCornerRadius(fallbackRadii) && hasAnyCornerRadius(cachedSnap.radii) {
					fallbackRadii = cachedSnap.radii
				}
			}
			p.mu.Unlock()

			if themeChanged {
				_ = wv.SetBackgroundColor(tok.PageBg)
			}
			p.populateSlotLoadMeta(evictSlot, gen, slotKey, rawHTML, sKey)
			doc := BuildSandboxedHTMLDocumentWithState(rawHTML, canonState, gen, tok)
			wv.Page().LoadHTML(doc, "")
			p.renderLiveHTMLSlot(c, slotKey, wv, h, false, true, fallbackBmp, safeWebViewCornerRadii(fallbackRadii, isDarwin))
			return true
		}
		p.totalDestroyed++
	}

	// 2b. Instant Frame-1 prewarmed spare hit: already allocated & WebKit-bootstrapped while idle,
	// so claim immediately without deferring a frame or running synchronous NewWebView.
	if evictSlot == nil && p.spare != nil && p.spare.wv != nil && !p.spare.wv.IsDestroyed() {
		spare := p.spare
		p.spare = nil
		stopSlotTimersLocked(spare)
		delete(p.deferredSlots, slotKey)
		if isPromoted {
			p.promotedSlot = ""
		}
		themeChanged := spare.dark != dark || spare.surface != curSurface || spare.themeSig != themeSig
		p.nextDocGen++
		gen := p.nextDocGen
		spare.slotKey = slotKey
		spare.lastRawHTML = rawHTML
		spare.lastStateJSON = canonState
		spare.lastHashSrc = hashSrc
		spare.onSetState = onSetState
		spare.htmlHash = hash
		spare.widthBucket = wBucket
		spare.dark = dark
		spare.surface = curSurface
		spare.themeSig = themeSig
		spare.scalePct = scalePct
		spare.gen = gen
		spare.lastFrame = curFrame
		spare.lastUsedAt = p.now()
		spare.ready = false
		spare.measured = false
		spare.painted = false
		spare.loadFinished = false
		spare.loadFailed = false
		spare.hasPriorContent = false // spare only ever held empty about:blank
		spare.hasFallbackOnMount = false
		spare.pendingLoads++ // preserves count if blank prewarm navigation is still finishing
		resetSlotCachedMetaLocked(spare)
		p.slots[slotKey] = spare
		p.totalPrewarmHits++
		p.totalCreated++
		wv := spare.wv
		var fallbackBmp *ui.Bitmap
		fallbackRadii := detectedRadii
		if hasCachedSnap && cachedSnap.bitmap != nil {
			fallbackBmp = cachedSnap.bitmap
			spare.hasFallbackOnMount = true
			if !hasAnyCornerRadius(fallbackRadii) && hasAnyCornerRadius(cachedSnap.radii) {
				fallbackRadii = cachedSnap.radii
			}
		}
		p.mu.Unlock()

		if themeChanged {
			_ = wv.SetBackgroundColor(tok.PageBg)
		}
		p.populateSlotLoadMeta(spare, gen, slotKey, rawHTML, sKey)
		doc := BuildSandboxedHTMLDocumentWithState(rawHTML, canonState, gen, tok)
		wv.Page().LoadHTML(doc, "")
		p.renderLiveHTMLSlot(c, slotKey, wv, h, false, false, fallbackBmp, safeWebViewCornerRadii(fallbackRadii, isDarwin))
		return true
	}

	// Defer cold brand-new WebView creation until after the first fast paint frame and cap
	// allocations per frame so opening documents with multiple htmlBlocks never freezes the UI thread.
	if evictSlot == nil && p.shouldDeferNewWebViewLocked(slotKey, curFrame) {
		var fallbackBmp *ui.Bitmap
		fallbackH := h
		fallbackRadii := detectedRadii
		if hasCachedSnap && cachedSnap.bitmap != nil {
			fallbackBmp = cachedSnap.bitmap
			if cachedSnap.heightDIP >= htmlMinHeightDIP {
				fallbackH = cachedSnap.heightDIP
			}
			if !hasAnyCornerRadius(fallbackRadii) && hasAnyCornerRadius(cachedSnap.radii) {
				fallbackRadii = cachedSnap.radii
			}
		}
		p.armWarmTimerLocked()
		p.mu.Unlock()
		p.renderDeferredHTMLSlot(c, slotKey, fallbackH, fallbackBmp, safeWebViewCornerRadii(fallbackRadii, isDarwin))
		return true
	}
	delete(p.deferredSlots, slotKey)
	p.frameNewWebViews++
	if isPromoted {
		p.promotedSlot = ""
	}
	sess := p.getOrCreateSessionLocked()
	p.nextDocGen++
	gen := p.nextDocGen
	p.mu.Unlock()

	if evictSlot != nil && evictSlot.wv != nil && !evictSlot.wv.IsDestroyed() {
		evictSlot.wv.Destroy()
	}

	// 3. Create new sandboxed WebView on demand.
	// Fill the native pane with the active page-matched backdrop (instead of Transparent: true)
	// so transparent HTML regions never punch through Mote's Metal glass island down to raw OS vibrancy.
	wv, err := p.win.NewWebView(mygo.WebViewOptions{
		BackgroundColor:   tok.PageBg,
		ScrollToContainer: true,
		Page: mygo.PageOptions{
			Untrusted:     true,
			Session:       sess,
			PreloadScript: htmlBlockPreloadJS,
		},
	})
	if err != nil || wv == nil {
		return false
	}

	isDyn := isDynamicHTMLContent(rawHTML)
	_, persistOK := p.checkPersistSlot(slotKey)
	dk := snapshotDiskKeyFromMem(sKey)
	dkID := dk.id()
	sl = &htmlLiveSlot{
		slotKey:       slotKey,
		wv:            wv,
		lastRawHTML:   rawHTML,
		lastStateJSON: canonState,
		lastHashSrc:   hashSrc,
		onSetState:    onSetState,
		htmlHash:      hash,
		widthBucket:   wBucket,
		dark:          dark,
		surface:       curSurface,
		themeSig:      themeSig,
		scalePct:      scalePct,
		gen:           gen,
		lastFrame:     curFrame,
		lastUsedAt:    p.now(),
		pendingLoads:  1,
		metaInit:      true,
		isDynamic:     isDyn,
		persistable:   persistOK,
		diskKey:       dk,
		diskKeyID:     dkID,
	}
	p.attachSecurityAndSizingHandlers(sl)

	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		wv.Destroy()
		return false
	}
	p.slots[slotKey] = sl
	p.totalCreated++
	var fallbackBmp *ui.Bitmap
	fallbackRadii, _ := p.getRadiiLocked(hKey)
	if snap, hasSnap := p.getSnapshotLocked(sKey, true); hasSnap && snap.bitmap != nil {
		fallbackBmp = snap.bitmap
		sl.hasFallbackOnMount = true
		if !hasAnyCornerRadius(fallbackRadii) && hasAnyCornerRadius(snap.radii) {
			fallbackRadii = snap.radii
		}
	}
	p.mu.Unlock()

	doc := BuildSandboxedHTMLDocumentWithState(rawHTML, canonState, gen, tok)
	wv.Page().LoadHTML(doc, "")
	p.renderLiveHTMLSlot(c, slotKey, wv, h, false, false, fallbackBmp, safeWebViewCornerRadii(fallbackRadii, isDarwin))
	return true
}

func resetSlotCachedMetaLocked(sl *htmlLiveSlot) {
	sl.metaInit = false
	sl.isDynamic = false
	sl.persistable = false
	sl.diskKey = htmlSnapshotDiskKey{}
	sl.diskKeyID = ""
	sl.snapshotFreshSet = false
}

func (p *HTMLBlockPool) populateSlotLoadMeta(sl *htmlLiveSlot, gen uint64, slotKey, rawHTML string, sKey htmlSnapshotKey) {
	isDyn := isDynamicHTMLContent(rawHTML)
	_, persistOK := p.checkPersistSlot(slotKey)
	dk := snapshotDiskKeyFromMem(sKey)
	dkID := dk.id()
	p.mu.Lock()
	if !p.closed && sl != nil && sl.gen == gen {
		sl.metaInit = true
		sl.isDynamic = isDyn
		sl.persistable = persistOK
		sl.diskKey = dk
		sl.diskKeyID = dkID
	}
	p.mu.Unlock()
}

func slotDiskKeyIDLocked(sl *htmlLiveSlot, sKey htmlSnapshotKey) string {
	dk := snapshotDiskKeyFromMem(sKey)
	if sl != nil && sl.diskKeyID != "" && sl.diskKey == dk {
		return sl.diskKeyID
	}
	id := dk.id()
	if sl != nil {
		sl.diskKey = dk
		sl.diskKeyID = id
	}
	return id
}

func slotKeyNotePrefix(slotKey string) string {
	// slotKey format: "<instanceID>:<noteID>:<blockID>" (or "...:lightbox" / "...:history").
	if strings.HasSuffix(slotKey, ":lightbox") || strings.HasSuffix(slotKey, ":history") {
		return ""
	}
	idx := strings.LastIndexByte(slotKey, ':')
	if idx <= 0 {
		return ""
	}
	return slotKey[:idx]
}

// slotKeyRawNoteID extracts noteID from "<instanceID>:<noteID>:<blockID>[:suffix]" for eviction.
func slotKeyRawNoteID(slotKey string) string {
	first := strings.IndexByte(slotKey, ':')
	if first <= 0 || first+1 >= len(slotKey) {
		return ""
	}
	rest := slotKey[first+1:]
	second := strings.IndexByte(rest, ':')
	if second <= 0 {
		return ""
	}
	return rest[:second]
}

// SlotKeyNoteID extracts the persistable workspace noteID from slotKey, returning "" for
// ephemeral views (lightbox, history preview, malformed keys).
func SlotKeyNoteID(slotKey string) string {
	if strings.HasSuffix(slotKey, ":lightbox") || strings.HasSuffix(slotKey, ":history") {
		return ""
	}
	return slotKeyRawNoteID(slotKey)
}

func (p *HTMLBlockPool) checkPersistSlot(slotKey string) (string, bool) {
	if p == nil || strings.HasSuffix(slotKey, ":lightbox") || strings.HasSuffix(slotKey, ":history") {
		return "", false
	}
	if p.cfg.ShouldPersistSlot != nil {
		nid, ok := p.cfg.ShouldPersistSlot(slotKey)
		if !ok || strings.TrimSpace(nid) == "" {
			return "", false
		}
		return nid, true
	}
	nid := SlotKeyNoteID(slotKey)
	return nid, nid != ""
}

func snapshotDiskKeyFromMem(sKey htmlSnapshotKey) htmlSnapshotDiskKey {
	return htmlSnapshotDiskKey{
		HTMLHash:    sKey.htmlHash,
		WidthBucket: sKey.widthBucket,
		Dark:        sKey.dark,
		Surface:     sKey.surface,
		ThemeSig:    sKey.themeSig,
		ScalePct:    sKey.scalePct,
	}
}

// maybeStartDiskSnapshotLoadLocked checks the in-memory disk index (zero disk I/O) on memory cache
// miss, seeds exact height/radii immediately, and dispatches bounded background PNG decoding.
// Caller must hold p.mu.
func (p *HTMLBlockPool) maybeStartDiskSnapshotLoadLocked(sKey htmlSnapshotKey, hKey htmlHeightKey) {
	store, epoch := p.activeDiskStoreLocked()
	if p.closed || store == nil {
		return
	}
	if snap, ok := p.getSnapshotLocked(sKey, false); ok && snap.bitmap != nil {
		return
	}
	if p.diskLoadEpoch != epoch {
		clear(p.diskLoadPending)
		p.diskLoadEpoch = epoch
	}
	if _, pending := p.diskLoadPending[sKey]; pending {
		return
	}
	entry, pngPath, ok := store.Lookup(snapshotDiskKeyFromMem(sKey), p.now())
	if !ok {
		return
	}
	if existingH, hasH := p.heights[hKey]; !hasH || existingH < htmlMinHeightDIP {
		p.setHeightLocked(hKey, entry.HeightDIP)
	}
	if _, hasR := p.radii[hKey]; !hasR && hasAnyCornerRadius(entry.Radii) {
		p.setRadiiLocked(hKey, entry.Radii)
	}
	if p.diskLoadPending == nil {
		p.diskLoadPending = make(map[htmlSnapshotKey]struct{})
	}
	p.diskLoadPending[sKey] = struct{}{}
	inv := p.invalidate
	sem := p.diskDecodeSem
	p.diskWG.Add(1)
	go func() {
		defer p.diskWG.Done()
		if sem != nil {
			sem <- struct{}{}
			defer func() { <-sem }()
		}
		clearPending := func() {
			p.mu.Lock()
			if p.diskLoadEpoch == epoch {
				delete(p.diskLoadPending, sKey)
			}
			p.mu.Unlock()
		}
		p.mu.Lock()
		curStore, curEpoch := p.activeDiskStoreLocked()
		aborted := p.closed || curEpoch != epoch || curStore != store
		p.mu.Unlock()
		if aborted {
			clearPending()
			return
		}
		pngBytes, err := os.ReadFile(pngPath)
		if err != nil || len(pngBytes) == 0 {
			store.DeleteKey(entry.Key)
			clearPending()
			return
		}
		bmp, err := ui.DecodeBitmap(pngBytes)
		if err != nil || bmp == nil {
			// Self-heal corrupt/truncated cached PNG silently; next live capture will regenerate.
			store.DeleteKey(entry.Key)
			clearPending()
			return
		}
		bw, bh := bmp.Size()
		if bw < 16 || bh < 16 {
			store.DeleteKey(entry.Key)
			clearPending()
			return
		}
		byteSize := bitmapByteSize(bmp)
		var tagNoteID string
		if len(entry.NoteIDs) > 0 {
			tagNoteID = entry.NoteIDs[0]
		}
		p.mu.Lock()
		if p.diskLoadEpoch == epoch {
			delete(p.diskLoadPending, sKey)
		}
		curStore, curEpoch = p.activeDiskStoreLocked()
		notify := false
		if !p.closed && curEpoch == epoch && curStore == store {
			if existing, exists := p.getSnapshotLocked(sKey, false); !exists || existing.bitmap == nil {
				if p.storeSnapshotMetaLocked(sKey, bmp, byteSize, entry.HeightDIP, entry.Radii, true, tagNoteID) {
					p.totalDiskHits++
					notify = true
				}
			}
		}
		p.mu.Unlock()
		if notify && inv != nil {
			inv()
		}
	}()
}

func isLiveMyGoWebView(wv *mygo.WebView) bool {
	return wv != nil && !wv.IsDestroyed()
}

// adoptWarmSameHashSlotLocked re-keys an idle warm slot holding the exact same HTML document
// within the same note when BlockEditor.SetDocument rotated transient block IDs on reopen.
// Caller must hold p.mu.
func (p *HTMLBlockPool) adoptWarmSameHashSlotLocked(slotKey string, hash [32]byte, curFrame uint64, isAlive func(*mygo.WebView) bool) *htmlLiveSlot {
	prefix := slotKeyNotePrefix(slotKey)
	if prefix == "" {
		return nil
	}
	if isAlive == nil {
		isAlive = isLiveMyGoWebView
	}
	for oldKey, cand := range p.slots {
		if oldKey == slotKey || cand == nil || cand.lastFrame == curFrame || cand.htmlHash != hash {
			continue
		}
		if slotKeyNotePrefix(oldKey) != prefix || !isAlive(cand.wv) {
			continue
		}
		delete(p.slots, oldKey)
		cand.slotKey = slotKey
		cand.metaInit = false
		cand.snapshotFreshSet = false
		p.slots[slotKey] = cand
		delete(p.deferredSlots, slotKey)
		p.totalRecycled++
		return cand
	}
	return nil
}

func (p *HTMLBlockPool) shouldDeferNewWebViewLocked(slotKey string, curFrame uint64) bool {
	if p.cfg.SyncCreate {
		return false
	}
	maxNew := p.cfg.MaxNewWebViewsPerFrame
	if maxNew <= 0 {
		maxNew = DefaultMaxNewHTMLWebViewsPerFrame
	}
	if p.frameNewWebViews >= maxNew {
		if p.deferredSlots == nil {
			p.deferredSlots = make(map[string]uint64)
		}
		if _, exists := p.deferredSlots[slotKey]; !exists {
			if len(p.deferredSlots) > 256 {
				clear(p.deferredSlots)
			}
			p.deferredSlots[slotKey] = curFrame
		}
		return true
	}
	if p.deferredSlots == nil {
		p.deferredSlots = make(map[string]uint64)
	}
	seenFrame, seen := p.deferredSlots[slotKey]
	if !seen || seenFrame == curFrame {
		if len(p.deferredSlots) > 256 {
			clear(p.deferredSlots)
		}
		p.deferredSlots[slotKey] = curFrame
		return true
	}
	return false
}

func (p *HTMLBlockPool) armWarmTimerLocked() {
	if p.closed || p.invalidate == nil || p.warmTimer != nil {
		return
	}
	inv := p.invalidate
	p.warmTimer = time.AfterFunc(htmlWebViewWarmDelay, func() {
		p.mu.Lock()
		p.warmTimer = nil
		active := !p.closed && len(p.deferredSlots) > 0
		p.mu.Unlock()
		if active {
			inv()
		}
	})
}

func (p *HTMLBlockPool) renderDeferredHTMLSlot(c *ui.Context, slotKey string, h float32, fallbackBmp *ui.Bitmap, radii [4]float32) {
	contracts.ReportHTMLBlockHeight(c, slotKey, h)
	wrap := ui.Box(c.Key("html-wv-wrap-" + slotKey)).FillWidth().Height(h).
		Draw(func(pt *ui.Painter, _ ui.Rect) { p.recordPainterScale(pt.Scale()) })
	wrap.Children(func() {
		if fallbackBmp != nil {
			img := ui.Image(c, fallbackBmp).Absolute().Top(0).Left(0).Right(0).Bottom(0).PassThrough()
			applyOptionalRadii(img, radii)
			return
		}
		ph := ui.Box(c).
			Absolute().Top(0).Left(0).Right(0).Bottom(0).
			Background(design.ColorSurfaceSubtle()).
			PassThrough()
		if hasAnyCornerRadius(radii) {
			ph.Radius(radii[0], radii[1], radii[2], radii[3])
		} else {
			ph.Radius(design.SurfaceRadiusBlock())
		}
	})
}

func (p *HTMLBlockPool) renderLiveHTMLSlot(c *ui.Context, slotKey string, wv *mygo.WebView, h float32, ready, maskUntilReady bool, fallbackBmp *ui.Bitmap, radii [4]float32) {
	// Keep the outer wrapper mounted permanently so ui.WebView is never reparented when ready flips.
	// When a cached Retina snapshot exists, paint it above OpHole until double-rAF paint commit so
	// reloads and restarts swap seamlessly with 0ms blank flash. For recycled/reloaded slots without
	// a snapshot, cover OpHole with the exact page-matched backdrop so previous HTML pixels never
	// flash through. Brand-new WebViews already have native BackgroundColor set to PageBg, so let
	// their first painted tiles appear immediately with no mask.
	contracts.ReportHTMLBlockHeight(c, slotKey, h)
	wrap := ui.Box(c.Key("html-wv-wrap-" + slotKey)).FillWidth().Height(h).
		Draw(func(pt *ui.Painter, _ ui.Rect) { p.recordPainterScale(pt.Scale()) })
	wrap.Children(func() {
		wvEl := ui.WebView(c.Key("html-wv-"+slotKey), wv).FillWidth().Height(h)
		applyOptionalRadii(wvEl, radii)
		if !ready {
			if fallbackBmp != nil {
				img := ui.Image(c, fallbackBmp).Absolute().Top(0).Left(0).Right(0).Bottom(0).PassThrough()
				applyOptionalRadii(img, radii)
			} else if maskUntilReady {
				pageBg := compositeColorOver(
					design.ColorSurfaceIslandCanvas(),
					design.ColorSurfaceWindowBackdrop(),
				)
				ph := ui.Box(c).
					Absolute().Top(0).Left(0).Right(0).Bottom(0).
					Background(pageBg).
					PassThrough()
				if hasAnyCornerRadius(radii) {
					ph.Radius(radii[0], radii[1], radii[2], radii[3])
				} else {
					ph.Radius(design.SurfaceRadiusBlock())
				}
			}
		} else {
			// A full-size HTML lightbox IS itself the foreground modal overlay; never cover its
			// own live WebView with the background glass-overlay mask or window topbar guard.
			isLightboxSlot := strings.HasSuffix(slotKey, ":lightbox")
			overlayActive := !isLightboxSlot && p.cfg.IsGlassOverlayActive != nil && p.cfg.IsGlassOverlayActive()
			topGuard := p.cfg.TopGlassGuardDIP
			if isLightboxSlot {
				topGuard = 0
			}
			if overlayActive {
				pageBg := compositeColorOver(
					design.ColorSurfaceIslandCanvas(),
					design.ColorSurfaceWindowBackdrop(),
				)
				bgBox := ui.Box(c.Key("html-wv-overlay-bg-" + slotKey)).
					Absolute().Top(0).Left(0).Right(0).Bottom(0).
					Background(pageBg).
					PassThrough()
				if fallbackBmp != nil {
					img := ui.Image(c.Key("html-wv-overlay-img-"+slotKey), fallbackBmp).
						Absolute().Top(0).Left(0).Right(0).Bottom(0).
						PassThrough()
					applyOptionalRadii(img, radii)
				} else if hasAnyCornerRadius(radii) {
					applyOptionalRadii(bgBox, radii)
				} else {
					bgBox.Radius(design.SurfaceRadiusBlock())
				}
			} else if topGuard > 0 {
				pageBg := compositeColorOver(
					design.ColorSurfaceIslandCanvas(),
					design.ColorSurfaceWindowBackdrop(),
				)
				bmp := fallbackBmp
				ui.Box(c.Key("html-wv-top-guard-" + slotKey)).
					Absolute().Top(0).Left(0).Right(0).Bottom(0).
					PassThrough().
					Draw(func(pt *ui.Painter, r ui.Rect) {
						if r.W <= 0 || r.H <= 0 || r.Y >= topGuard || r.Y+r.H <= 0 {
							return
						}
						overlap := min(r.H, topGuard-r.Y)
						coverRect := ui.Rect{X: r.X, Y: r.Y, W: r.W, H: overlap}
						if bmp != nil {
							pt.Fill(coverRect, pageBg, 0)
							bw, bh := bmp.Size()
							dst := r
							if bw > 0 && bh > 0 && pt.Scale() > 0 {
								bmpDipH := float32(bh) / pt.Scale()
								if math.Abs(float64(bmpDipH-r.H)) > 2 {
									dst.H = bmpDipH
								}
							}
							pt.Clip(coverRect, 0, func() {
								pt.ImageRegion(bmp, ui.Rect{}, dst, ui.ImageOptions{})
							})
							return
						}
						// Before the first Retina snapshot finishes capturing, paint the canvas
						// backdrop beneath the topbar band so glass pills never refract black OpHole.
						barH := max(float32(0), min(r.H, (topGuard-14)-r.Y))
						if barH > 0 {
							pt.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: barH}, pageBg, 0)
						}
						fadeTop := r.Y + barH
						fadeH := min(r.Y+r.H-fadeTop, 16)
						if fadeH > 0 {
							pt.FillGradient(ui.Rect{X: r.X, Y: fadeTop, W: r.W, H: fadeH}, ui.LinearGradient{
								From:  pageBg,
								To:    ui.Transparent,
								Angle: 180,
							}, 0)
						}
					})
			}
		}
	})
}

// PromoteSlot marks slotKey to receive a live WebView on the next frame (used when clicking a snapshot).
func (p *HTMLBlockPool) PromoteSlot(slotKey string) {
	if p == nil || slotKey == "" {
		return
	}
	p.mu.Lock()
	p.promotedSlot = slotKey
	inv := p.invalidate
	p.mu.Unlock()
	if inv != nil {
		inv()
	}
}

func (p *HTMLBlockPool) attachSecurityAndSizingHandlers(sl *htmlLiveSlot) {
	pg := sl.wv.Page()
	pg.SetPermissionHandler(func(mygo.PermissionRequest) bool { return false })
	pg.OnWillDownload(func(e *mygo.DownloadEvent) { e.PreventDefault() })
	pg.SetWindowOpenHandler(func(req mygo.WindowOpenRequest) *mygo.WindowOptions {
		if IsMoteInternalURL(req.URL) {
			p.dispatchNavigateTarget(req.URL, false)
			return nil
		}
		if IsSafeExternalURL(req.URL) {
			u := req.URL
			go func() { _ = mygo.Shell.OpenExternal(u) }()
		}
		return nil
	})
	pg.OnWillNavigate(func(e *mygo.NavigateEvent) {
		raw := strings.TrimSpace(e.URL)
		if raw == "" || raw == "about:blank" || strings.HasPrefix(strings.ToLower(raw), "data:") {
			return
		}
		e.PreventDefault()
		if IsMoteInternalURL(raw) {
			p.dispatchNavigateTarget(raw, false)
			return
		}
		if e.UserInitiated && IsSafeExternalURL(raw) {
			go func() { _ = mygo.Shell.OpenExternal(raw) }()
		}
	})
	pg.OnPageTitleUpdated(func(e *mygo.TitleEvent) {
		e.PreventDefault()
		if gen, msg, ok := ParseIPCBridgeTitle(e.Title); ok {
			p.handleIPCBridgeMessage(sl, gen, msg)
			return
		}
		if gen, ok := ParsePaintTitle(e.Title); ok {
			p.mu.Lock()
			if p.closed || sl.gen == 0 || sl.gen != gen {
				p.mu.Unlock()
				return
			}
			sl.painted = true
			if sl.pendingLoads > 1 {
				sl.pendingLoads = 1
			}
			becameReady := false
			if sl.loadFinished || sl.loadFailed || !sl.hasFallbackOnMount {
				if sl.revealTimer != nil {
					sl.revealTimer.Stop()
					sl.revealTimer = nil
				}
				sl.revealSeq++
				if !sl.ready {
					sl.ready = true
					sl.hasPriorContent = false
					becameReady = true
				}
			} else {
				// Keep cached Retina snapshot visible briefly while external images/CDN scripts
				// finish loading, capped so interactivity is never blocked by a hanging host.
				p.armRevealFallbackLocked(sl, gen, htmlSnapshotLoadWaitCap)
			}
			if sl.measured && sl.loadFinished && !sl.loadFailed {
				p.scheduleSnapshotLocked(sl)
			}
			inv := p.invalidate
			p.mu.Unlock()
			if becameReady && inv != nil {
				inv()
			}
			return
		}
		gen, newH, newRadii, ok := ParseLayoutTitle(e.Title)
		if !ok {
			return
		}
		p.mu.Lock()
		if p.closed || sl.gen == 0 || sl.gen != gen {
			p.mu.Unlock()
			return
		}
		hKey := htmlHeightKey{htmlHash: sl.htmlHash, widthBucket: sl.widthBucket}
		oldH := p.heights[hKey]
		changed := math.Abs(float64(newH-oldH)) >= 1.0
		if changed {
			p.setHeightLocked(hKey, newH)
			sl.snapshotFreshSet = false
		}
		oldRadii, hadRadii := p.radii[hKey]
		radiiChanged := !cornerRadiiEqual(newRadii, oldRadii)
		if radiiChanged || (!hadRadii && hasAnyCornerRadius(newRadii)) {
			p.setRadiiLocked(hKey, newRadii)
			sl.snapshotFreshSet = false
		}
		sl.measured = true
		if sl.pendingLoads > 1 {
			sl.pendingLoads = 1
		}
		// Wait for double-rAF __mote_p:<gen> before lifting any snapshot/mask overlay so WebKit's
		// compositor has committed a live frame (zero 1-frame blank flash). Arm a short safety
		// fallback timer so throttled rAF never leaves a slot masked indefinitely.
		if !sl.ready && !sl.painted && (sl.loadFinished || sl.loadFailed || !sl.hasFallbackOnMount) {
			p.armRevealFallbackLocked(sl, gen, htmlPaintRevealFallbackDelay)
		}
		if sl.painted && sl.loadFinished && !sl.loadFailed {
			p.scheduleSnapshotLocked(sl)
		}
		inv := p.invalidate
		p.mu.Unlock()
		if (changed || radiiChanged) && inv != nil {
			inv()
		}
	})
	completeLoad := func(failed bool) {
		p.mu.Lock()
		becameReady := false
		if !p.closed && sl.wv != nil && !sl.wv.IsDestroyed() {
			if sl.pendingLoads > 0 {
				sl.pendingLoads--
			}
			if sl.gen == 0 {
				// Idle prewarm about:blank navigation completed cleanly.
				p.mu.Unlock()
				return
			}
			if sl.pendingLoads <= 0 {
				if failed {
					sl.loadFailed = true
				} else {
					sl.loadFinished = true
				}
				if sl.painted || failed {
					if sl.revealTimer != nil {
						sl.revealTimer.Stop()
						sl.revealTimer = nil
					}
					sl.revealSeq++
					if !sl.ready {
						sl.ready = true
						sl.hasPriorContent = false
						becameReady = true
					}
				} else if sl.measured || !sl.hasFallbackOnMount {
					p.armRevealFallbackLocked(sl, sl.gen, htmlPaintRevealFallbackDelay)
				}
				if sl.measured && sl.painted && sl.loadFinished && !sl.loadFailed {
					p.scheduleSnapshotLocked(sl)
				}
			}
		}
		inv := p.invalidate
		p.mu.Unlock()
		if becameReady && inv != nil {
			inv()
		}
	}
	pg.OnDidFinishLoad(func() { completeLoad(false) })
	pg.OnDidFailLoad(func(*mygo.LoadError) { completeLoad(true) })
}

func (p *HTMLBlockPool) armRevealFallbackLocked(sl *htmlLiveSlot, gen uint64, delay time.Duration) {
	if p.closed || sl == nil || sl.ready || sl.gen != gen || gen == 0 {
		return
	}
	if sl.revealTimer != nil {
		sl.revealTimer.Stop()
	}
	sl.revealSeq++
	seq := sl.revealSeq
	inv := p.invalidate
	sl.revealTimer = time.AfterFunc(delay, func() {
		p.mu.Lock()
		if sl.revealSeq == seq {
			sl.revealTimer = nil
		}
		becameReady := false
		if !p.closed && sl.gen == gen && sl.revealSeq == seq && !sl.ready {
			sl.ready = true
			sl.hasPriorContent = false
			becameReady = true
		}
		p.mu.Unlock()
		if becameReady && inv != nil {
			inv()
		}
	})
}

func (p *HTMLBlockPool) applyThemeAsync(sl *htmlLiveSlot, wv *mygo.WebView, dark bool, expectedThemeSig string) {
	expectedSurface := theme.Surface()
	tok := CurrentHTMLThemeTokens(dark)
	css := BuildHTMLThemeCSS(tok)
	cssJSON, err := json.Marshal(css)
	if err != nil {
		return
	}
	js := fmt.Sprintf(
		`(function(css, dark){ var el = document.getElementById('__mote_theme'); if (el) el.textContent = css; if (document.documentElement) document.documentElement.dataset.theme = dark ? 'dark' : 'light'; if (window.__moteUpdateTheme) window.__moteUpdateTheme(css, dark); })(%s, %t)`,
		string(cssJSON), dark,
	)
	pageBg := tok.PageBg
	p.mu.Lock()
	if !p.tryEnterBgLocked() {
		p.mu.Unlock()
		return
	}
	p.mu.Unlock()
	go func() {
		defer p.bgWG.Done()
		if wv == nil || wv.IsDestroyed() {
			return
		}
		p.mu.Lock()
		stale := p.closed || sl.wv != wv || sl.dark != dark || sl.surface != expectedSurface || sl.themeSig != expectedThemeSig
		p.mu.Unlock()
		if stale {
			return
		}
		_ = wv.SetBackgroundColor(pageBg)
		if p.isClosed() || wv.IsDestroyed() {
			return
		}
		_, _ = wv.Page().Eval(js)
		p.mu.Lock()
		if !p.closed && sl.wv == wv && sl.dark == dark && sl.surface == expectedSurface && sl.themeSig == expectedThemeSig && !wv.IsDestroyed() {
			p.scheduleSnapshotLocked(sl)
		}
		p.mu.Unlock()
	}()
}

func sumSHA256String(s string) [32]byte {
	if len(s) == 0 {
		return sha256.Sum256(nil)
	}
	return sha256.Sum256(unsafe.Slice(unsafe.StringData(s), len(s)))
}

func (p *HTMLBlockPool) putActiveOverflowHashLocked(slotKey, rawHTML string, hash [32]byte) {
	for i := range p.activeOverflowHashes {
		if p.activeOverflowHashes[i].slotKey == slotKey {
			p.activeOverflowHashes[i] = htmlActiveOverflowHash{
				slotKey:   slotKey,
				rawHTML:   rawHTML,
				hash:      hash,
				lastFrame: p.frameGen,
			}
			return
		}
	}
	entry := htmlActiveOverflowHash{
		slotKey:   slotKey,
		rawHTML:   rawHTML,
		hash:      hash,
		lastFrame: p.frameGen,
	}
	if len(p.activeOverflowHashes) < maxActiveOverflowHashEntries {
		p.activeOverflowHashes = append(p.activeOverflowHashes, entry)
		return
	}
	evictIdx := 0
	for i := 1; i < len(p.activeOverflowHashes); i++ {
		if p.activeOverflowHashes[i].lastFrame < p.activeOverflowHashes[evictIdx].lastFrame {
			evictIdx = i
		}
	}
	p.activeOverflowHashes[evictIdx] = entry
}

func (p *HTMLBlockPool) removeActiveOverflowHashLocked(slotKey string) {
	for i := range p.activeOverflowHashes {
		if p.activeOverflowHashes[i].slotKey == slotKey {
			last := len(p.activeOverflowHashes) - 1
			p.activeOverflowHashes[i] = p.activeOverflowHashes[last]
			p.activeOverflowHashes[last] = htmlActiveOverflowHash{}
			p.activeOverflowHashes = p.activeOverflowHashes[:last]
			return
		}
	}
}

func (p *HTMLBlockPool) pruneActiveOverflowHashesLocked() {
	if len(p.activeOverflowHashes) == 0 {
		return
	}
	kept := p.activeOverflowHashes[:0]
	for i := range p.activeOverflowHashes {
		e := p.activeOverflowHashes[i]
		if e.lastFrame == p.frameGen {
			kept = append(kept, e)
		}
	}
	for i := len(kept); i < len(p.activeOverflowHashes); i++ {
		p.activeOverflowHashes[i] = htmlActiveOverflowHash{}
	}
	p.activeOverflowHashes = kept
}

func (p *HTMLBlockPool) clearActiveOverflowHashesLocked() {
	for i := range p.activeOverflowHashes {
		p.activeOverflowHashes[i] = htmlActiveOverflowHash{}
	}
	p.activeOverflowHashes = nil
}

// contentHashLocked returns the SHA-256 digest of rawHTML for slotKey, reusing cached hashes
// from live slots, the bounded overflow hash cache, and (for >2 MiB active-frame strings)
// a 2-entry frame-scoped reference table released in EndFrame. Caller must hold p.mu; p.mu is
// temporarily released on a cache miss and returns ok=false if the pool closes during hashing.
func (p *HTMLBlockPool) contentHashLocked(slotKey, rawHTML string) ([32]byte, bool) {
	if sl, exists := p.slots[slotKey]; exists && sl != nil {
		if (sl.lastHashSrc != "" && sl.lastHashSrc == rawHTML) || (sl.lastHashSrc == "" && sl.lastRawHTML == rawHTML) {
			return sl.htmlHash, true
		}
	}
	if entry, exists := p.hashCache[slotKey]; exists && entry.lastRawHTML == rawHTML {
		p.hashSeq++
		entry.lastUsed = p.hashSeq
		p.hashCache[slotKey] = entry
		return entry.hash, true
	}
	for i := range p.activeOverflowHashes {
		e := &p.activeOverflowHashes[i]
		if e.slotKey == slotKey && len(e.rawHTML) == len(rawHTML) &&
			unsafe.StringData(e.rawHTML) == unsafe.StringData(rawHTML) {
			e.lastFrame = p.frameGen
			return e.hash, true
		}
	}
	p.mu.Unlock()
	hash := sumSHA256String(rawHTML)
	p.mu.Lock()
	if p.closed {
		return [32]byte{}, false
	}
	p.putHashCacheLocked(slotKey, rawHTML, hash)
	return hash, true
}

func (p *HTMLBlockPool) putHashCacheLocked(slotKey, rawHTML string, hash [32]byte) {
	if p.hashCache == nil {
		p.hashCache = make(map[string]htmlHashCacheEntry)
	}
	if old, exists := p.hashCache[slotKey]; exists {
		p.hashCacheBytes -= int64(len(old.lastRawHTML))
		delete(p.hashCache, slotKey)
		if p.hashCacheBytes < 0 {
			p.hashCacheBytes = 0
		}
	}
	maxCount := p.cfg.MaxCachedHashes
	if maxCount <= 0 {
		maxCount = DefaultMaxCachedHTMLHashes
	}
	maxBytes := p.cfg.MaxCachedHashBytes
	if maxBytes <= 0 {
		maxBytes = DefaultMaxCachedHTMLHashBytes
	}
	entryBytes := int64(len(rawHTML))
	if entryBytes > maxSingleCachedHTMLHashBytes || entryBytes > maxBytes {
		if entryBytes > maxSingleCachedHTMLHashBytes {
			p.putActiveOverflowHashLocked(slotKey, rawHTML, hash)
		} else {
			p.removeActiveOverflowHashLocked(slotKey)
		}
		return
	}
	p.removeActiveOverflowHashLocked(slotKey)
	for len(p.hashCache) >= maxCount || p.hashCacheBytes+entryBytes > maxBytes {
		var oldestKey string
		var oldestSeq uint64 = math.MaxUint64
		found := false
		for k, v := range p.hashCache {
			if !found || v.lastUsed < oldestSeq {
				oldestKey = k
				oldestSeq = v.lastUsed
				found = true
			}
		}
		if !found {
			break
		}
		p.hashCacheBytes -= int64(len(p.hashCache[oldestKey].lastRawHTML))
		delete(p.hashCache, oldestKey)
	}
	if p.hashCacheBytes < 0 {
		p.hashCacheBytes = 0
	}
	p.hashSeq++
	p.hashCache[slotKey] = htmlHashCacheEntry{
		lastRawHTML: rawHTML,
		hash:        hash,
		lastUsed:    p.hashSeq,
	}
	p.hashCacheBytes += entryBytes
}

func bitmapByteSize(bmp *ui.Bitmap) int64 {
	if bmp == nil {
		return 0
	}
	bw, bh := bmp.Size()
	if bw <= 0 || bh <= 0 {
		return 0
	}
	return int64(bw) * int64(bh) * 4
}

func putSnapshotMapEntry(m map[htmlSnapshotKey]*htmlSnapshotEntry, seq *uint64, totalBytes *int64, maxCount int, maxBytes int64, sKey htmlSnapshotKey, entry *htmlSnapshotEntry) bool {
	if entry == nil || entry.bitmap == nil {
		return false
	}
	byteSize := entry.byteSize
	if byteSize < 0 {
		byteSize = 0
	}
	if byteSize == 0 {
		byteSize = bitmapByteSize(entry.bitmap)
	}
	entry.byteSize = byteSize
	if old, exists := m[sKey]; exists {
		if old != nil {
			*totalBytes -= old.byteSize
		}
		delete(m, sKey)
		if *totalBytes < 0 {
			*totalBytes = 0
		}
	}
	// Never retain a single decoded snapshot larger than the total byte budget (and avoid
	// evicting smaller useful snapshots when rejecting it).
	if byteSize > maxBytes {
		return false
	}
	*seq++
	entry.lastUsed = *seq
	m[sKey] = entry
	*totalBytes += byteSize

	// Enforce bounded snapshot cache count and total decoded RGBA byte budget (LRU eviction).
	for (maxCount > 0 && len(m) > maxCount) || *totalBytes > maxBytes {
		var oldestKey htmlSnapshotKey
		var oldestSeq uint64 = math.MaxUint64
		found := false
		for k, v := range m {
			if k == sKey {
				continue
			}
			vSeq := uint64(0)
			if v != nil {
				vSeq = v.lastUsed
			}
			if !found || vSeq < oldestSeq {
				oldestKey = k
				oldestSeq = vSeq
				found = true
			}
		}
		if !found {
			break
		}
		if old := m[oldestKey]; old != nil {
			*totalBytes -= old.byteSize
		}
		delete(m, oldestKey)
	}
	if *totalBytes < 0 {
		*totalBytes = 0
	}
	return true
}

func evictSnapshotNotesFromMap(m map[htmlSnapshotKey]*htmlSnapshotEntry, totalBytes *int64, dropSet map[string]struct{}) {
	for k, e := range m {
		if e != nil && e.noteID != "" {
			if _, hit := dropSet[e.noteID]; hit {
				*totalBytes -= e.byteSize
				delete(m, k)
			}
		}
	}
	if *totalBytes < 0 {
		*totalBytes = 0
	}
}

func clearMemoryOnlySnapshotsFromMap(m map[htmlSnapshotKey]*htmlSnapshotEntry, totalBytes *int64) {
	for k, e := range m {
		if e == nil || !e.persisted {
			if e != nil {
				*totalBytes -= e.byteSize
			}
			delete(m, k)
		}
	}
	if *totalBytes < 0 {
		*totalBytes = 0
	}
}

func (p *HTMLBlockPool) getSnapshotLocked(sKey htmlSnapshotKey, touch bool) (htmlSnapshotEntry, bool) {
	if p.shared != nil {
		return p.shared.getSnapshot(sKey, touch)
	}
	e, ok := p.snapshots[sKey]
	if !ok || e == nil {
		return htmlSnapshotEntry{}, false
	}
	if touch {
		p.snapSeq++
		e.lastUsed = p.snapSeq
	}
	return *e, true
}

func (p *HTMLBlockPool) findNearestSnapshotLocked(htmlHash [32]byte, widthBucket int, dark bool, surface theme.SurfacePreset, themeSig string) (htmlSnapshotEntry, bool) {
	if p.shared != nil {
		return p.shared.findNearestSnapshot(htmlHash, widthBucket, dark, surface, themeSig)
	}
	return findNearestSnapshotInMap(p.snapshots, htmlHash, widthBucket, dark, surface, themeSig)
}

func (p *HTMLBlockPool) snapshotStatsLocked() (count int, totalBytes int64) {
	if p.shared != nil {
		return p.shared.snapshotStats()
	}
	return len(p.snapshots), p.snapshotBytes
}

func (p *HTMLBlockPool) tryAcquireSnapshotLocked(now time.Time) (bool, time.Duration) {
	if p.shared != nil {
		return p.shared.tryAcquireSnapshot(now)
	}
	if p.snapshotBusy {
		return false, htmlSnapshotStagger
	}
	if !p.lastSnapshotAt.IsZero() {
		if elapsed := now.Sub(p.lastSnapshotAt); elapsed < htmlSnapshotStagger {
			return false, htmlSnapshotStagger - elapsed
		}
	}
	p.snapshotBusy = true
	return true, 0
}

func (p *HTMLBlockPool) releaseSnapshot(now time.Time) {
	if p.shared != nil {
		p.shared.releaseSnapshot(now)
		return
	}
	p.mu.Lock()
	p.snapshotBusy = false
	p.lastSnapshotAt = now
	p.mu.Unlock()
}

func (p *HTMLBlockPool) hasFreshSnapshotLocked(sKey htmlSnapshotKey, hKey htmlHeightKey) bool {
	snap, ok := p.getSnapshotLocked(sKey, false)
	if !ok || snap.bitmap == nil {
		return false
	}
	curH := p.heights[hKey]
	if snap.heightDIP < htmlMinHeightDIP || curH < htmlMinHeightDIP {
		return false
	}
	return math.Abs(float64(snap.heightDIP-curH)) < 1.0
}

func (p *HTMLBlockPool) storeSnapshotLocked(sKey htmlSnapshotKey, bmp *ui.Bitmap, byteSize int64, heightDIP float32) bool {
	return p.storeSnapshotMetaLocked(sKey, bmp, byteSize, heightDIP, [4]float32{}, false, "")
}

func (p *HTMLBlockPool) storeSnapshotMetaLocked(sKey htmlSnapshotKey, bmp *ui.Bitmap, byteSize int64, heightDIP float32, radii [4]float32, persisted bool, noteID string) bool {
	entry := &htmlSnapshotEntry{
		bitmap:    bmp,
		byteSize:  byteSize,
		heightDIP: heightDIP,
		radii:     radii,
		persisted: persisted,
		noteID:    noteID,
	}
	if p.shared != nil {
		return p.shared.storeSnapshot(sKey, entry)
	}
	maxCount := p.cfg.MaxCachedSnapshots
	if maxCount <= 0 {
		maxCount = DefaultMaxCachedHTMLSnapshots
	}
	maxBytes := p.cfg.MaxCachedSnapshotBytes
	if maxBytes <= 0 {
		maxBytes = DefaultMaxCachedHTMLSnapshotBytes
	}
	return putSnapshotMapEntry(p.snapshots, &p.snapSeq, &p.snapshotBytes, maxCount, maxBytes, sKey, entry)
}

func (p *HTMLBlockPool) hasFreshSnapshotForSlotLocked(sl *htmlLiveSlot, sKey htmlSnapshotKey, hKey htmlHeightKey) bool {
	memFresh := p.hasFreshSnapshotLocked(sKey, hKey)
	store, _ := p.activeDiskStoreLocked()
	if store == nil || sl == nil {
		return memFresh
	}
	curH := p.heights[hKey]
	curRadii := p.radii[hKey]
	// Never invoke cfg.ShouldPersistSlot (which may call visTracker.Update) while holding p.mu;
	// rely on metadata precomputed outside p.mu when loading the slot.
	persistable := sl.persistable
	if !sl.metaInit && p.cfg.ShouldPersistSlot == nil &&
		!strings.HasSuffix(sl.slotKey, ":lightbox") && !strings.HasSuffix(sl.slotKey, ":history") {
		persistable = SlotKeyNoteID(sl.slotKey) != ""
	}
	if !persistable {
		return memFresh
	}
	isDyn := sl.isDynamic
	if !sl.metaInit {
		isDyn = isDynamicHTMLContent(sl.lastRawHTML)
		sl.isDynamic = isDyn
	}
	diskID := slotDiskKeyIDLocked(sl, sKey)
	diskFresh := store.HasFreshByID(diskID, curH, curRadii, isDyn, p.now())
	if memFresh && diskFresh {
		return true
	}
	// If disk already holds a fresh static snapshot (currently loading asynchronously or loaded soon),
	// avoid redundant main-thread WKWebView.takeSnapshot PNG encoding.
	return diskFresh && !isDyn
}

// scheduleSnapshotLocked arms a debounced background CapturePage() snapshot so overflow blocks
// and future restarts have a crisp 2x Retina bitmap ready. Caller must hold p.mu.
func (p *HTMLBlockPool) scheduleSnapshotLocked(sl *htmlLiveSlot) {
	if sl == nil || sl.wv == nil || p.closed || sl.gen == 0 {
		return
	}
	sKey := htmlSnapshotKey{
		htmlHash:    sl.htmlHash,
		widthBucket: sl.widthBucket,
		dark:        sl.dark,
		surface:     sl.surface,
		themeSig:    sl.themeSig,
		scalePct:    sl.scalePct,
	}
	hKey := htmlHeightKey{htmlHash: sl.htmlHash, widthBucket: sl.widthBucket}
	if p.hasFreshSnapshotForSlotLocked(sl, sKey, hKey) {
		if snap, ok := p.getSnapshotLocked(sKey, true); ok && snap.bitmap != nil && !sl.isDynamic {
			_, curEpoch := p.activeDiskStoreLocked()
			sl.snapshotFreshSet = true
			sl.snapshotFreshKey = sKey
			sl.snapshotFreshH = p.heights[hKey]
			sl.snapshotFreshEpoch = curEpoch
		}
		if sl.captureTimer != nil {
			sl.captureTimer.Stop()
			sl.captureTimer = nil
		}
		return
	}
	sl.snapshotFreshSet = false
	if sl.captureTimer != nil {
		sl.captureTimer.Stop()
	}
	gen := sl.gen
	wv := sl.wv
	sl.captureSeq++
	seq := sl.captureSeq
	delay := p.cfg.SnapshotDelay
	if delay <= 0 {
		delay = DefaultHTMLSnapshotDelay
	}
	sl.captureTimer = time.AfterFunc(delay, func() {
		p.captureSnapshotAsync(sl, wv, gen, seq, sKey, hKey)
	})
}

func (p *HTMLBlockPool) captureSnapshotAsync(sl *htmlLiveSlot, wv *mygo.WebView, gen, seq uint64, sKey htmlSnapshotKey, hKey htmlHeightKey) {
	p.mu.Lock()
	if sl.captureSeq == seq {
		sl.captureTimer = nil
	}
	if p.closed || wv == nil || wv.IsDestroyed() || !p.tryEnterBgLocked() {
		p.mu.Unlock()
		return
	}
	defer p.bgWG.Done()

	if !sl.metaInit && sl.gen == gen {
		slotKeyCopy := sl.slotKey
		rawCopy := sl.lastRawHTML
		p.mu.Unlock()
		p.populateSlotLoadMeta(sl, gen, slotKeyCopy, rawCopy, sKey)
		p.mu.Lock()
	}

	// Require layout measurement (width >= 16), double-rAF paint commit, complete resource load
	// (no failed external requests), and active visibility so half-loaded/0x0/error frames are
	// never cached in memory or persisted to disk.
	if p.closed || wv.IsDestroyed() || !sl.measured || !sl.painted || !sl.loadFinished || sl.loadFailed ||
		sl.lastFrame != p.frameGen || sl.gen != gen ||
		sl.dark != sKey.dark || sl.surface != sKey.surface ||
		sl.themeSig != sKey.themeSig || sl.scalePct != sKey.scalePct ||
		sl.widthBucket != sKey.widthBucket || sl.capturePending {
		p.mu.Unlock()
		return
	}
	if p.hasFreshSnapshotForSlotLocked(sl, sKey, hKey) {
		if snap, ok := p.getSnapshotLocked(sKey, true); ok && snap.bitmap != nil && !sl.isDynamic {
			_, curEpoch := p.activeDiskStoreLocked()
			sl.snapshotFreshSet = true
			sl.snapshotFreshKey = sKey
			sl.snapshotFreshH = p.heights[hKey]
			sl.snapshotFreshEpoch = curEpoch
		}
		p.mu.Unlock()
		return
	}
	// Serialize and stagger Retina PNG snapshots globally across pools so macOS
	// WKWebView.takeSnapshot never fires multiple main-thread PNG encodes simultaneously.
	if acquired, wait := p.tryAcquireSnapshotLocked(p.now()); !acquired {
		if sl.captureTimer != nil {
			sl.captureTimer.Stop()
		}
		sl.captureSeq++
		retrySeq := sl.captureSeq
		sl.captureTimer = time.AfterFunc(wait, func() {
			p.captureSnapshotAsync(sl, wv, gen, retrySeq, sKey, hKey)
		})
		p.mu.Unlock()
		return
	}
	capturedH := p.heights[hKey]
	capturedRadii := p.radii[hKey]
	capturedSlotKey := sl.slotKey
	store, epoch := p.activeDiskStoreLocked()
	sl.capturePending = true
	p.mu.Unlock()

	defer func() {
		p.releaseSnapshot(p.now())
		p.mu.Lock()
		sl.capturePending = false
		p.mu.Unlock()
	}()

	pngBytes, err := wv.CapturePage()
	if err != nil || len(pngBytes) == 0 || p.isClosed() {
		return
	}
	bmp, err := ui.DecodeBitmap(pngBytes)
	if err != nil || bmp == nil || p.isClosed() {
		return
	}
	bw, bh := bmp.Size()
	if bw < 16 || bh < 16 {
		return
	}
	byteSize := bitmapByteSize(bmp)

	noteID, allowPersist := p.checkPersistSlot(capturedSlotKey)
	rawNoteID := slotKeyRawNoteID(capturedSlotKey)

	p.mu.Lock()
	curStore, curEpoch := p.activeDiskStoreLocked()
	if p.closed || curEpoch != epoch || sl.gen != gen ||
		sl.dark != sKey.dark || sl.surface != sKey.surface ||
		sl.themeSig != sKey.themeSig || sl.scalePct != sKey.scalePct ||
		sl.widthBucket != sKey.widthBucket || sl.loadFailed {
		p.mu.Unlock()
		return
	}
	// Avoid overwriting a newer matching-height snapshot with a stale-height capture.
	if p.hasFreshSnapshotLocked(sKey, hKey) && math.Abs(float64(p.heights[hKey]-capturedH)) >= 1.0 {
		p.mu.Unlock()
		return
	}
	finalRadii := capturedRadii
	if curRadii, ok := p.radii[hKey]; ok {
		finalRadii = curRadii
	}
	if p.storeSnapshotMetaLocked(sKey, bmp, byteSize, capturedH, finalRadii, allowPersist && store != nil, rawNoteID) && !sl.isDynamic {
		sl.snapshotFreshSet = true
		sl.snapshotFreshKey = sKey
		sl.snapshotFreshH = capturedH
		sl.snapshotFreshEpoch = epoch
	}
	shouldWriteDisk := allowPersist && store != nil && curStore == store && noteID != ""
	if shouldWriteDisk {
		p.diskWG.Add(1)
	}
	notifySnapshotOnly := p.snapshotOnlyMiss && p.invalidate != nil
	inv := p.invalidate
	p.mu.Unlock()
	if notifySnapshotOnly {
		inv()
	}

	if shouldWriteDisk {
		// wv.CapturePage returns a freshly allocated immutable PNG slice only read by ui.DecodeBitmap
		// and store.Put, so hand it off directly without an extra multi-megabyte copy.
		dKey := snapshotDiskKeyFromMem(sKey)
		go func() {
			defer p.diskWG.Done()
			// Double-check fail-closed privacy gate right before and right after writing to disk
			// so hiding/deleting a note mid-capture leaves zero plaintext PNG residue (zero TOCTOU).
			nidBefore, okBefore := p.checkPersistSlot(capturedSlotKey)
			if !okBefore || nidBefore != noteID {
				return
			}
			if putErr := store.Put(dKey, pngBytes, capturedH, finalRadii, noteID, p.now()); putErr != nil {
				return
			}
			nidAfter, okAfter := p.checkPersistSlot(capturedSlotKey)
			if !okAfter || nidAfter != noteID {
				store.DeleteNotes(noteID)
			}
		}()
	}
}
