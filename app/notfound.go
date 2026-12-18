package main

const notFoundHTML = `<!DOCTYPE html><html lang="ca"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>404 — Arribo!</title><style>:root{color-scheme:light dark}*{box-sizing:border-box}body{margin:0;min-height:100dvh;display:flex;align-items:center;justify-content:center;font-family:system-ui,-apple-system,sans-serif;background:#111315;color:#e8eaed;padding:1.5rem}@media(prefers-color-scheme:light){body{background:#f3f4f6;color:#1f1f1f}}main{max-width:420px;text-align:center}h1{font-size:2.5rem;margin:0 0 .5rem;color:#34d399}@media(prefers-color-scheme:light){h1{color:#006950}}p{margin:0 0 1.25rem;opacity:.85;line-height:1.5}nav{display:flex;gap:.6rem;justify-content:center;flex-wrap:wrap}a{padding:.55rem 1rem;border-radius:999px;text-decoration:none;font-weight:600;border:1px solid currentColor;color:inherit;font-size:.9rem}</style></head><body><main><h1>404</h1><p>Aquesta pàgina no existeix. Torna al mapa en directe o al planificador de rutes.</p><nav><a href="/">Mapa general</a><a href="/plan">Com anar-hi</a><a href="/dades">Dades</a></nav></main></body></html>`

func (s *Server) sendNotFoundOrHome(q *xreq, res *xres) error {
	if q.pathname == "/" || q.pathname == "/index.html" {
		return s.sendPage(res, "index.html")
	}
	res.status = 404
	res.h.Set("Content-Type", "text/html; charset=utf-8")
	res.h.Set("Cache-Control", "no-store")
	res.send([]byte(notFoundHTML))
	return nil
}
