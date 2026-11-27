// jsdom test environment helpers for ProseMirror geometry APIs
const zeroRect: DOMRect = {
  x: 0,
  y: 0,
  top: 0,
  left: 0,
  bottom: 0,
  right: 0,
  width: 0,
  height: 0,
  toJSON: () => ({}),
};

const emptyRectList = {
  length: 0,
  item: () => null,
  [Symbol.iterator]: function* () {},
} as unknown as DOMRectList;

if (typeof Range !== 'undefined') {
  if (!Range.prototype.getClientRects) {
    Range.prototype.getClientRects = () => emptyRectList;
  }
  if (!Range.prototype.getBoundingClientRect) {
    Range.prototype.getBoundingClientRect = () => zeroRect;
  }
}

if (typeof Element !== 'undefined' && !Element.prototype.getClientRects) {
  Element.prototype.getClientRects = () => emptyRectList;
}

if (
  typeof Text !== 'undefined' &&
  !(Text.prototype as unknown as { getClientRects?: () => DOMRectList }).getClientRects
) {
  (Text.prototype as unknown as { getClientRects: () => DOMRectList }).getClientRects = () =>
    emptyRectList;
}
