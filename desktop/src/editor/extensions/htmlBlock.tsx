import React, { useEffect, useMemo, useRef, useState } from 'react';
import { Node, mergeAttributes, NodeViewWrapper, ReactNodeViewRenderer, type NodeViewProps } from '@tiptap/react';
import { Maximize2, MessageSquare, X } from 'lucide-react';
import { useWorkspace } from '../../state/useWorkspace';

export interface HtmlBlockContextCallbacks {
  onCommentBlock?: (blockId: string) => void;
}

const MAX_STATE_BYTES = 64 * 1024;

function buildSrcDoc(
  rawHTML: string,
  stateJson: string,
  dark: boolean,
  nonce: string,
): string {
  const safeState = (() => {
    try {
      const s = stateJson?.trim() || '{}';
      if (s.length <= MAX_STATE_BYTES && JSON.parse(s)) {
        return s.replace(/</g, '\\u003c').replace(/>/g, '\\u003e').replace(/&/g, '\\u0026');
      }
    } catch {
      // fall back
    }
    return '{}';
  })();

  const vars = dark
    ? `--mote-bg:#14171f;--mote-surface:#1c202a;--mote-card:#202531;--mote-fg:#f1f5f9;--mote-text:#f1f5f9;--mote-muted:#94a3b8;--mote-border:rgba(255,255,255,0.1);--mote-accent:#3b9cff;--mote-accent-soft:rgba(59,156,255,0.16);color-scheme:dark;`
    : `--mote-bg:#ffffff;--mote-surface:#f8fafc;--mote-card:#ffffff;--mote-fg:#0f172a;--mote-text:#0f172a;--mote-muted:#64748b;--mote-border:rgba(15,23,42,0.1);--mote-accent:#007aff;--mote-accent-soft:rgba(0,122,255,0.12);color-scheme:light;`;

  return `<!doctype html>
<html class="${dark ? 'dark' : ''}">
<head>
<meta charset="utf-8"/>
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data: blob:; font-src data:; connect-src 'none';"/>
<style>
:root{${vars}}
html,body{margin:0;padding:0;background:transparent;color:var(--mote-fg);font-family:-apple-system,BlinkMacSystemFont,"SF Pro Text","PingFang SC",sans-serif;overflow:hidden;}
*{box-sizing:border-box;}
a{color:var(--mote-accent);}
</style>
<script>
(function(){
  var NONCE=${JSON.stringify(nonce)};
  var _state=${safeState};
  var _pending={};
  var _listeners=[];
  var _reqSeq=0;
  function post(payload){ parent.postMessage(Object.assign({__moteHtml:true,nonce:NONCE},payload),'*'); }
  window.mote={
    getState:function(){ return JSON.parse(JSON.stringify(_state)); },
    setState:function(patch){
      if(patch && typeof patch==='object'){
        _state=Object.assign({},_state,patch);
        post({op:'setState',state:JSON.stringify(_state)});
      }
      return window.mote.getState();
    },
    navigate:function(target,opts){
      post({op:'navigate',target:String(target||''),split:Boolean(opts&&opts.split)});
    },
    queryCollection:function(ref,opts){
      return new Promise(function(resolve,reject){
        var reqId='r'+(++_reqSeq);
        _pending[reqId]={resolve:resolve,reject:reject};
        post({op:'queryCollection',reqId:reqId,collectionRef:String(ref||''),view:opts&&opts.view||'',limit:opts&&opts.limit||50});
      });
    },
    onDataChange:function(fn){
      if(typeof fn==='function'){ _listeners.push(fn); }
      return function(){ _listeners=_listeners.filter(function(f){return f!==fn;}); };
    }
  };
  window.addEventListener('message',function(ev){
    var d=ev.data;
    if(!d || d.__moteHost!==true || d.nonce!==NONCE) return;
    if(d.op==='queryResult' && _pending[d.reqId]){
      var p=_pending[d.reqId]; delete _pending[d.reqId];
      if(d.error) p.reject(new Error(d.error)); else p.resolve(d.data);
    } else if(d.op==='dataChange'){
      _listeners.forEach(function(fn){ try{fn(d.event);}catch(_){} });
    }
  });
  document.addEventListener('click',function(e){
    var a=e.target && e.target.closest ? e.target.closest('a') : null;
    if(!a) return;
    var wl=a.getAttribute('data-wikilink');
    var href=a.getAttribute('href')||'';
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
</script>
</head>
<body>${rawHTML}</body>
</html>`;
}

function HtmlBlockNodeView({ node, updateAttributes, editor }: NodeViewProps) {
  const { api, isDark, navigate, openDeepLink, workspace, sseTick, lastEvent } = useWorkspace();
  const rawHTML = String(node.attrs.html ?? '');
  const stateJson = String(node.attrs.state ?? '{}');
  const blockId = String(node.attrs.id ?? '');
  const [height, setHeight] = useState(140);
  const [lightbox, setLightbox] = useState(false);
  const iframeRef = useRef<HTMLIFrameElement | null>(null);
  const nonceRef = useRef(`mhb-${Math.random().toString(36).slice(2, 10)}`);

  const srcDoc = useMemo(
    () => buildSrcDoc(rawHTML, stateJson, isDark, nonceRef.current),
    // Keep iframe stable while editing state internally; rebuild only when rawHTML or theme changes
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [rawHTML, isDark],
  );

  // Forward workspace SSE data changes to live window.mote.onDataChange listeners
  useEffect(() => {
    if (!sseTick || !iframeRef.current?.contentWindow) return;
    iframeRef.current.contentWindow.postMessage(
      { __moteHost: true, nonce: nonceRef.current, op: 'dataChange', event: lastEvent },
      '*',
    );
  }, [sseTick, lastEvent]);

  useEffect(() => {
    const onMessage = async (ev: MessageEvent) => {
      const d = ev.data as Record<string, unknown> | null;
      if (!d || d.__moteHtml !== true || d.nonce !== nonceRef.current) return;
      if (d.op === 'resize' && typeof d.height === 'number' && d.height >= 40) {
        setHeight(d.height);
      } else if (d.op === 'setState' && typeof d.state === 'string' && d.state.length <= MAX_STATE_BYTES) {
        updateAttributes({ state: d.state });
      } else if (d.op === 'navigate' && typeof d.target === 'string') {
        const target = d.target.trim();
        const split = Boolean(d.split);
        if (/^mote:\/\//i.test(target)) {
          openDeepLink(target);
        } else {
          const clean = target.replace(/^\[\[|\]\]$/g, '').trim();
          const match = workspace?.notes.find(
            (n) => !n.deleted_at && (n.id === clean || n.title.toLowerCase() === clean.toLowerCase()),
          );
          if (match) navigate({ kind: 'note', noteId: match.id }, { split });
        }
      } else if (d.op === 'queryCollection' && typeof d.reqId === 'string' && typeof d.collectionRef === 'string') {
        const win = iframeRef.current?.contentWindow;
        try {
          const ref = d.collectionRef.trim();
          const col = workspace?.databases.find(
            (db) => !db.deleted_at && (db.id === ref || db.name.toLowerCase() === ref.toLowerCase()),
          );
          const colId = col?.id ?? ref;
          const res = await api.listCollectionRecords(colId, {
            view: typeof d.view === 'string' && d.view ? d.view : undefined,
            limit: typeof d.limit === 'number' ? d.limit : 50,
          });
          win?.postMessage({ __moteHost: true, nonce: nonceRef.current, op: 'queryResult', reqId: d.reqId, data: res }, '*');
        } catch (err) {
          win?.postMessage(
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

  return (
    <NodeViewWrapper className="group relative my-3" contentEditable={false}>
      <div className="relative overflow-hidden rounded-xl border border-[var(--mote-border)] bg-[var(--mote-card)] transition-colors hover:border-[var(--mote-border-strong)]">
        {/* Subtle hover-only controls (zero prose competition, zero layout jitter) */}
        <div className="mote-no-print pointer-events-none absolute top-2 right-2 z-10 flex items-center gap-1 opacity-0 transition-opacity group-hover:pointer-events-auto group-hover:opacity-100">
          {onComment && (
            <button
              type="button"
              title="Comment on HTML block"
              onClick={() => onComment(blockId || 'htmlBlock')}
              className="mote-chrome flex h-7 w-7 items-center justify-center rounded-lg border text-[var(--mote-muted)] shadow-sm hover:text-[var(--mote-amber)] cursor-pointer"
            >
              <MessageSquare className="h-3.5 w-3.5" />
            </button>
          )}
          <button
            type="button"
            title="Expand preview"
            onClick={() => setLightbox(true)}
            className="mote-chrome flex h-7 w-7 items-center justify-center rounded-lg border text-[var(--mote-muted)] shadow-sm hover:text-[var(--mote-fg)] cursor-pointer"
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
          className="block w-full border-0 bg-transparent"
        />
      </div>

      {lightbox && (
        <div
          className="fixed inset-0 z-[70] flex items-center justify-center bg-black/50 p-6 backdrop-blur-sm"
          onClick={() => setLightbox(false)}
        >
          <div
            className="mote-glass relative flex h-[84vh] w-[88vw] max-w-5xl flex-col overflow-hidden rounded-2xl p-4"
            onClick={(e) => e.stopPropagation()}
          >
            <div className="mb-2 flex items-center justify-between">
              <span className="text-xs font-medium text-[var(--mote-muted)]">Live HTML Block Preview</span>
              <button
                type="button"
                onClick={() => setLightbox(false)}
                className="rounded-lg p-1 text-[var(--mote-muted)] hover:text-[var(--mote-fg)] cursor-pointer"
              >
                <X className="h-4 w-4" />
              </button>
            </div>
            <iframe
              title="Mote Live HTML Block Expanded"
              sandbox="allow-scripts"
              srcDoc={srcDoc}
              className="h-full w-full flex-1 rounded-xl border border-[var(--mote-border)] bg-transparent"
            />
          </div>
        </div>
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
