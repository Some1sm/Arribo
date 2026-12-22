/**
 * The background worker of the network map: strokes hundreds of routes off the page's thread and
 * hands back the picture (networkRoutes.ts).
 */
import { paintRoutes, type RouteOrder, type RouteStroke } from './routePaint';

const scope = self as unknown as {
  onmessage: ((event: MessageEvent<RouteOrder>) => void) | null;
  postMessage: (message: ImageBitmap, transfer: Transferable[]) => void;
};
let strokes: readonly RouteStroke[] = [];
let canvas: OffscreenCanvas | undefined;
let context: OffscreenCanvasRenderingContext2D | null = null;

scope.onmessage = ({ data }) => {
  if ('strokes' in data) {
    strokes = data.strokes;
    return;
  }
  const { view, visible } = data;
  strokes.forEach((stroke, i) => { stroke.visible = visible[i] === 1; });
  if (!canvas) {
    canvas = new OffscreenCanvas(1, 1);
    // Drawn by the processor: stroking on the graphics card would hold up the page's own frames.
    context = canvas.getContext('2d', { willReadFrequently: true });
  }
  // Setting the size also clears it.
  canvas.width = view.width * view.ratio;
  canvas.height = view.height * view.ratio;
  if (context) paintRoutes(context, strokes, view);
  const picture = canvas.transferToImageBitmap();
  scope.postMessage(picture, [picture]);
};
