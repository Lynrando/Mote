import { useEffect, useMemo, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import { Node, mergeAttributes, NodeViewWrapper, ReactNodeViewRenderer, type NodeViewProps } from '@tiptap/react';
import { Code, Maximize2, MessageSquare, X } from 'lucide-react';
import { BLOB_URLS_UPDATED_EVENT } from '../../api/client';
import { useOptionalWorkspace } from '../../state/useWorkspace';

export interface HtmlBlockContextCallbacks {
  onCommentBlock?: (blockId: string) => void;
}

const MAX_STATE_BYTES = 64 * 1024;
const HTML_BLOCK_CSP =
  "default-src 'none'; script-src 'unsafe-inline' 'unsafe-eval' https: data: blob:; style-src 'unsafe-inline' https: data:; img-src mote-asset: https: data: blob:; font-src https: data:; media-src mote-asset: https: data: blob:; worker-src blob:; connect-src 'none'; frame-src 'none'; object-src 'none'; base-uri 'none'; form-action 'none';";

function themeVarsCss(dark: boolean): string {
  return dark
    ? `--mote-bg:#14171f;--mote-page-bg:#14171f;--mote-surface:#1c202a;--mote-card:#202531;--mote-fg:#f1f5f9;--mote-text:#f1f5f9;--mote-muted:#94a3b8;--mote-border:rgba(255,255,255,0.1);--mote-accent:#3b9cff;--mote-link:#3b9cff;--mote-accent-soft:rgba(59,156,255,0.16);--mote-font-sans:-apple-system,BlinkMacSystemFont,"SF Pro Text","PingFang SC",sans-serif;--mote-font-mono:"SF Mono",Menlo,Monaco,Consolas,monospace;color-scheme:dark;`
    : `--mote-bg:#ffffff;--mote-page-bg:#ffffff;--mote-surface:#f8fafc;--mote-card:#ffffff;--mote-fg:#0f172a;--mote-text:#0f172a;--mote-muted:#64748b;--mote-border:rgba(15,23,42,0.1);--mote-accent:#007aff;--mote-link:#007aff;--mote-accent-soft:rgba(0,122,255,0.12);--mote-font-sans:-apple-system,BlinkMacSystemFont,"SF Pro Text","PingFang SC",sans-serif;--mote-font-mono:"SF Mono",Menlo,Monaco,Consolas,monospace;color-scheme:light;`;
}

function rewriteLocalAssets(html: string): string {
  return html.replace(
    /(["'(])(?:(?:\.?\/)?assets\/|\/api\/v1\/blobs\/)([a-fA-F0-9]{64})(?:\.[a-zA-Z0-9]+)?(?=["')?#])/g,
    '$1mote-asset://$2',
  );
}

function buildSrcDoc(rawHTML: string, stateJson: string, dark: boolean, nonce: string): string {
  const safeState = (() => {
    try {
      const s = stateJson?.trim() || '{}';
      if (new TextEncoder().encode(s).length <= MAX_STATE_BYTES && JSON.parse(s) !== undefined) {
        return s.replace(/</g, '\\u003c').replace(/>/g, '\\u003e').replace(/&/g, '\\u0026');
      }
    } catch {
      // fall back
    }
    return '{}';
  })();

  const lightVars = themeVarsCss(false);
  const darkVars = themeVarsCss(true);
  const injectedHead = `<meta charset="utf-8"/>
<meta http-equiv="Content-Security-Policy" content="${HTML_BLOCK_CSP}"/>
<style id="__mote_theme_style">
:root{${dark ? darkVars : lightVars}}
html,body{margin:0;padding:0;background:transparent;color:var(--mote-fg);font-family:var(--mote-font-sans);overflow:hidden;}
*{box-sizing:border-box;}
a{color:var(--mote-link);}
</style>
<script>
(function(){
  var NONCE=${JSON.stringify(nonce)};
  var LIGHT_VARS=${JSON.stringify(lightVars)};
  var DARK_VARS=${JSON.stringify(darkVars)};
  var MAX_BYTES=${MAX_STATE_BYTES};
  var _state=${safeState};
  var _dark=${dark ? 'true' : 'false'};
  var _pending={};
  var _dataListeners=[];
  var _themeListeners=[];
  var _reqSeq=0;
  function post(payload){ parent.postMessage(Object.assign({__moteHtml:true,nonce:NONCE},payload),'*'); }
  function byteLen(s){ return typeof TextEncoder!=='undefined' ? new TextEncoder().encode(s).length : s.length*2; }
  function applyTheme(isDark){
    _dark=Boolean(isDark);
    document.documentElement.classList.toggle('dark',_dark);
    document.documentElement.setAttribute('data-theme',_dark?'dark':'light');
    var st=document.getElementById('__mote_theme_style');
    if(st){ st.textContent=':root{'+(_dark?DARK_VARS:LIGHT_VARS)+'}html,body{margin:0;padding:0;background:transparent;color:var(--mote-fg);font-family:var(--mote-font-sans);overflow:hidden;}*{box-sizing:border-box;}a{color:var(--mote-link);}'; }
    _themeListeners.forEach(function(fn){ try{fn(_dark?'dark':'light');}catch(_){} });
  }
  window.mote={
    getState:function(){ return JSON.parse(JSON.stringify(_state)); },
    setState:function(patch,opts){
      var next=(opts && opts.replace)
        ? patch
        : (patch && typeof patch==='object' && !Array.isArray(patch) && _state && typeof _state==='object' && !Array.isArray(_state))
          ? Object.assign({},_state,patch)
          : patch;
      var serialized=JSON.stringify(next===undefined?{}:next);
      if(byteLen(serialized)>MAX_BYTES){ throw new RangeError('HTML block state exceeds 64 KiB limit'); }
      _state=JSON.parse(serialized);
      post({op:'setState',state:serialized});
      setTimeout(reportHeight,0);
      return window.mote.getState();
    },
    navigate:function(target,opts){
      post({op:'navigate',target:String(target||''),split:Boolean(opts&&opts.split)});
    },
    queryCollection:function(ref,opts){
      return new Promise(function(resolve,reject){
        var trimmed=String(ref||'').trim();
        if(!trimmed){ reject(new Error('Collection reference is required')); return; }
        var reqId='r'+(++_reqSeq);
        var timeoutMs=(opts && typeof opts.timeoutMs==='number' && opts.timeoutMs>0)?opts.timeoutMs:15000;
        var timer=setTimeout(function(){
          if(_pending[reqId]){ delete _pending[reqId]; reject(new Error('Collection query timed out')); }
        }, timeoutMs);
        _pending[reqId]={resolve:function(v){clearTimeout(timer);resolve(v);},reject:function(e){clearTimeout(timer);reject(e);}};
        post({op:'queryCollection',reqId:reqId,collectionRef:trimmed,view:opts&&opts.view||'',limit:opts&&opts.limit||50});
      });
    },
    onDataChange:function(fn){
      if(typeof fn==='function'){ _dataListeners.push(fn); }
      return function(){ _dataListeners=_dataListeners.filter(function(f){return f!==fn;}); };
    },
    onThemeChange:function(fn){
      if(typeof fn==='function'){ _themeListeners.push(fn); }
      return function(){ _themeListeners=_themeListeners.filter(function(f){return f!==fn;}); };
    },
    getTheme:function(){ return _dark?'dark':'light'; }
  };
  window.addEventListener('message',function(ev){
    var d=ev.data;
    if(!d || d.__moteHost!==true || d.nonce!==NONCE) return;
    if(d.op==='queryResult' && _pending[d.reqId]){
      var p=_pending[d.reqId]; delete _pending[d.reqId];
      if(d.error) p.reject(new Error(d.error)); else p.resolve(d.data);
    } else if(d.op==='dataChange'){
      _dataListeners.forEach(function(fn){ try{fn(d.event);}catch(_){} });
    } else if(d.op==='themeChange'){
      applyTheme(d.dark);
    }
  });
  document.addEventListener('click',function(e){
    var el=e.target && e.target.closest ? e.target.closest('[data-wikilink], a') : null;
    if(!el) return;
    var wl=el.getAttribute('data-wikilink');
    var href=el.getAttribute('href')||'';
    if(wl){ e.preventDefault(); window.mote.navigate('[['+wl+']]',{split:e.metaKey||e.ctrlKey}); }
    else if(/^mote:\\/\\//i.test(href)){ e.preventDefault(); window.mote.navigate(href,{split:e.metaKey||e.ctrlKey}); }
  });
  function reportHeight(){
    var h=Math.max(document.body?document.body.scrollHeight:0, document.documentElement?document.documentElement.scrollHeight:0, 48);
    post({op:'resize',height:Math.min(Math.ceil(h), 2400)});
  }
  window.addEventListener('load',function(){
    reportHeight();
    if(typeof ResizeObserver!=='undefined' && document.body){
      new ResizeObserver(reportHeight).observe(document.body);
    }
    setTimeout(reportHeight, 120);
  });
})();
</script>`;

  const rewritten = rewriteLocalAssets(rawHTML);
  const trimmed = rewritten.trim();
  if (/^<!doctype\s+html/i.test(trimmed) || /^<html[\s>]/i.test(trimmed)) {
    if (/<head[\s>]/i.test(rewritten)) {
      return rewritten.replace(/<head([^>]*)>/i, `<head$1>${injectedHead}`);
    }
    if (/<html([^>]*)>/i.test(rewritten)) {
      return rewritten.replace(/<html([^>]*)>/i, `<html$1><head>${injectedHead}</head>`);
    }
  }
  return `<!doctype html>
<html class="${dark ? 'dark' : ''}" data-theme="${dark ? 'dark' : 'light'}">
<head>${injectedHead}</head>
<body>${rewritten}</body>
</html>`;
}

function HtmlBlockNodeView({ node, updateAttributes, editor }: NodeViewProps) {
  const ws = useOptionalWorkspace();
  const api = ws?.api ?? null;
  const isDark = ws ? ws.isDark : typeof document !== 'undefined' && document.documentElement.classList.contains('dark');
  const navigate = ws?.navigate;
  const openDeepLink = ws?.openDeepLink;
  const workspace = ws?.workspace ?? null;
  const sseTick = ws?.sseTick ?? 0;
  const lastEvent = ws?.lastEvent ?? null;
  const rawHTML = String(node.attrs.html ?? '');
  const stateJson = String(node.attrs.state ?? '{}');
  const blockId = String(node.attrs.id ?? '');
  const [height, setHeight] = useState(140);
  const [lightboxHeight, setLightboxHeight] = useState<number | null>(null);
  const [hovered, setHovered] = useState(false);
  const [lightbox, setLightbox] = useState(false);
  const [blobUrlVersion, setBlobUrlVersion] = useState(0);
  const iframeRef = useRef<HTMLIFrameElement | null>(null);
  const lightboxIframeRef = useRef<HTMLIFrameElement | null>(null);
  const nonceRef = useRef(`mhb-${Math.random().toString(36).slice(2, 10)}`);
  const initialDarkRef = useRef(isDark);

  const hasLocalAssets =
    rawHTML.includes('assets/') || rawHTML.includes('mote-asset://') || rawHTML.includes('/blobs/');

  useEffect(() => {
    if (!hasLocalAssets || typeof window === 'undefined') return;
    const onUpdated = () => setBlobUrlVersion((v) => v + 1);
    window.addEventListener(BLOB_URLS_UPDATED_EVENT, onUpdated);
    return () => window.removeEventListener(BLOB_URLS_UPDATED_EVENT, onUpdated);
  }, [hasLocalAssets]);

  const resolvedAssetHTML = useMemo(() => {
    void blobUrlVersion;
    return hasLocalAssets ? rewriteLocalAssets(rawHTML) : rawHTML;
  }, [rawHTML, hasLocalAssets, blobUrlVersion]);

  const srcDoc = useMemo(
    () => buildSrcDoc(resolvedAssetHTML, stateJson, initialDarkRef.current, nonceRef.current),
    // Keep iframe alive across state & theme changes (theme updates via postMessage without destroying JS state!)
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [resolvedAssetHTML],
  );

  // Build fresh Lightbox srcDoc with current live stateJson when lightbox opens
  const lightboxSrcDoc = useMemo(
    () => (lightbox ? buildSrcDoc(resolvedAssetHTML, stateJson, isDark, nonceRef.current) : ''),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [lightbox, resolvedAssetHTML],
  );

  // Live theme sync without reloading iframe
  useEffect(() => {
    const msg = { __moteHost: true, nonce: nonceRef.current, op: 'themeChange', dark: isDark };
    iframeRef.current?.contentWindow?.postMessage(msg, '*');
    lightboxIframeRef.current?.contentWindow?.postMessage(msg, '*');
  }, [isDark]);

  // Forward workspace SSE data changes to both inline & lightbox iframes
  useEffect(() => {
    if (!sseTick) return;
    const msg = { __moteHost: true, nonce: nonceRef.current, op: 'dataChange', event: lastEvent };
    iframeRef.current?.contentWindow?.postMessage(msg, '*');
    lightboxIframeRef.current?.contentWindow?.postMessage(msg, '*');
  }, [sseTick, lastEvent]);

  // Close Lightbox on Esc
  useEffect(() => {
    if (!lightbox) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        setLightbox(false);
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [lightbox]);

  useEffect(() => {
    const onMessage = async (ev: MessageEvent) => {
      const d = ev.data as Record<string, unknown> | null;
      if (!d || d.__moteHtml !== true || d.nonce !== nonceRef.current) return;
      const replyTarget = (ev.source as Window | null) ?? iframeRef.current?.contentWindow;
      if (d.op === 'resize' && typeof d.height === 'number' && d.height >= 40) {
        if (ev.source === iframeRef.current?.contentWindow) setHeight(d.height);
        else if (ev.source === lightboxIframeRef.current?.contentWindow) setLightboxHeight(d.height);
      } else if (d.op === 'setState' && typeof d.state === 'string' && new TextEncoder().encode(d.state).length <= MAX_STATE_BYTES) {
        updateAttributes({ state: d.state });
      } else if (d.op === 'navigate' && typeof d.target === 'string') {
        const target = d.target.trim();
        const split = Boolean(d.split);
        if (/^mote:\/\//i.test(target)) {
          openDeepLink?.(target);
        } else {
          // Support [[Title#Heading|Alias]] syntax cleanly
          const stripped = target.replace(/^\[\[|\]\]$/g, '').split('|')[0].trim();
          const hashIdx = stripped.indexOf('#');
          const titlePart = (hashIdx >= 0 ? stripped.slice(0, hashIdx) : stripped).trim();
          const headingPart = hashIdx >= 0 ? stripped.slice(hashIdx + 1).trim() : undefined;
          const match = workspace?.notes.find(
            (n) => !n.deleted_at && !n.effective_hidden && (n.id === titlePart || n.title.toLowerCase() === titlePart.toLowerCase()),
          );
          if (match) navigate?.({ kind: 'note', noteId: match.id, heading: headingPart }, { split });
        }
      } else if (d.op === 'queryCollection' && typeof d.reqId === 'string' && typeof d.collectionRef === 'string') {
        try {
          if (!api || !workspace) throw new Error('Collection queries require a Mote workspace');
          const ref = d.collectionRef.trim();
          if (!ref) throw new Error('Collection reference is required');
          const col = workspace.databases.find(
            (db) => !db.deleted_at && !db.hidden_at && (db.id === ref || db.name.toLowerCase() === ref.toLowerCase()),
          );
          if (!col) throw new Error(`Collection "${ref}" not found`);
          const res = await api.listCollectionRecords(col.id, {
            view: typeof d.view === 'string' && d.view ? d.view : undefined,
            limit: typeof d.limit === 'number' ? d.limit : 50,
          });
          const colProps = (workspace?.properties || []).filter((p) => !p.deleted_at && p.database_id === col.id);
          const colViews = (workspace?.views || []).filter((v) => !v.deleted_at && v.database_id === col.id);
          const rawRecs = Array.isArray(res.records) ? res.records : [];
          replyTarget?.postMessage(
            {
              __moteHost: true,
              nonce: nonceRef.current,
              op: 'queryResult',
              reqId: d.reqId,
              data: {
                ...res,
                collection: col,
                properties: colProps,
                views: colViews,
                records: rawRecs,
                rows: rawRecs,
              },
            },
            '*',
          );
        } catch (err) {
          replyTarget?.postMessage(
            {
              __moteHost: true,
              nonce: nonceRef.current,
              op: 'queryResult',
              reqId: d.reqId,
              error: err instanceof Error ? err.message : String(err),
            },
            '*',
          );
        }
      }
    };
    window.addEventListener('message', onMessage);
    return () => window.removeEventListener('message', onMessage);
  }, [api, navigate, openDeepLink, updateAttributes, workspace]);

  const onComment = (editor.storage as unknown as { htmlBlock?: HtmlBlockContextCallbacks }).htmlBlock?.onCommentBlock;
  const htmlTitle = useMemo(() => {
    const m = /<title[^>]*>([^<]+)<\/title>/i.exec(rawHTML || '');
    return m?.[1]?.trim() || 'HTML preview';
  }, [rawHTML]);

  return (
    <NodeViewWrapper className="relative my-3" contentEditable={false}>
      {/* Pure-preview borderless HTML block (1:1 main/blocks_code_math.go — zero permanent header chrome) */}
      <div
        data-mote-html-block="true"
        onMouseEnter={() => setHovered(true)}
        onMouseLeave={() => setHovered(false)}
        className="group relative rounded-[22px] border border-transparent transition-colors hover:border-[var(--mote-border)]"
      >
        {/* Hover-only floating Liquid Glass corner pill (top-2 right-2, r=18px) */}
        <div
          className={`mote-glass mote-no-print absolute top-2 right-2 z-20 flex items-center gap-0.5 rounded-[18px] p-[3px] transition-opacity ${
            hovered ? 'opacity-100' : 'opacity-0 group-hover:opacity-100 focus-within:opacity-100 hover:opacity-100'
          }`}
        >
          {onComment && (
            <button
              type="button"
              title="Comment on HTML block"
              onClick={() => onComment(blockId || 'htmlBlock')}
              className="flex h-[26px] w-[26px] items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
            >
              <MessageSquare className="h-3.5 w-3.5" />
            </button>
          )}
          <button
            type="button"
            title="Expand preview"
            onClick={() => setLightbox(true)}
            className="flex h-[26px] w-[26px] items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
          >
            <Maximize2 className="h-3.5 w-3.5" />
          </button>
        </div>

        <iframe
          ref={iframeRef}
          title="Mote Live HTML Block"
          sandbox="allow-scripts"
          srcDoc={srcDoc}
          style={{ height: `${height}px` }}
          className="block w-full rounded-[20px] border-0 bg-transparent"
        />
      </div>

      {/* Exact 1:1 main HTML Preview GlassSheet Lightbox (26px radius, 44px header, muted <> icon + title + X only) */}
      {lightbox &&
        createPortal(
          <div
            className="mote-scrim mote-fade-in fixed inset-0 z-[80] flex items-center justify-center p-12"
            onClick={() => setLightbox(false)}
          >
            <div
              className="mote-glass-sheet mote-sheet-in relative flex max-h-[calc(100vh-96px)] w-[min(1120px,calc(100vw-96px))] flex-col overflow-hidden rounded-[24px]"
              onClick={(e) => e.stopPropagation()}
            >
              <div className="flex h-[44px] shrink-0 items-center justify-between gap-2 border-b border-[var(--mote-border)] px-[14px]">
                <div className="flex min-w-0 items-center gap-2">
                  <Code className="h-[15px] w-[15px] shrink-0 text-[var(--mote-muted)]" />
                  <span className="truncate text-[14px] font-semibold text-[var(--mote-fg)]">{htmlTitle}</span>
                </div>
                <button
                  type="button"
                  title="Close (Esc)"
                  aria-label="Close HTML preview"
                  onClick={() => setLightbox(false)}
                  className="inline-flex h-[26px] w-[26px] shrink-0 items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
                >
                  <X className="h-4 w-4" />
                </button>
              </div>
              <div className="min-h-0 flex-1 overflow-auto px-[16px] pt-[12px] pb-[16px]">
                <iframe
                  ref={lightboxIframeRef}
                  title="Mote Live HTML Block Expanded"
                  sandbox="allow-scripts"
                  srcDoc={lightboxSrcDoc}
                  style={{ height: `${Math.min(Math.max((lightboxHeight ?? height) + 12, 120), window.innerHeight - 176)}px` }}
                  className="block w-full rounded-[14px] border-0 bg-transparent"
                />
              </div>
            </div>
          </div>,
          document.body,
        )}
    </NodeViewWrapper>
  );
}

export const HtmlBlockExtension = Node.create({
  name: 'htmlBlock',
  group: 'block',
  atom: true,
  draggable: true,
  selectable: true,

  addStorage() {
    return {
      onCommentBlock: undefined as ((blockId: string) => void) | undefined,
    };
  },

  addAttributes() {
    return {
      html: { default: '' },
      state: { default: '' },
      id: { default: '' },
    };
  },

  parseHTML() {
    return [{ tag: 'div[data-mote-html-block]' }];
  },

  renderHTML({ HTMLAttributes }) {
    return ['div', mergeAttributes(HTMLAttributes, { 'data-mote-html-block': 'true' })];
  },

  addNodeView() {
    return ReactNodeViewRenderer(HtmlBlockNodeView);
  },
});
