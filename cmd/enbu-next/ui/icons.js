const paths = {
  plus: "M5 12h14M12 5v14",
  close: "M6 6l12 12M18 6 6 18",
  check: "m4 12 5 5L20 6",
  down: "m6 9 6 6 6-6",
  right: "m9 6 6 6-6 6",
  arrow: "M5 12h14m-6-6 6 6-6 6",
  download: "M12 3v12m-5-5 5 5 5-5M4 15v4a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-4",
  upload: "M12 15V3m-5 5 5-5 5 5M4 15v4a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-4",
  folder: "M3 7V5q0-1 2-1h5l2 3h8q1 0 1 2v9q0 2-2 2H5q-2 0-2-2V7ZM3 10h18",
  files: "M6 3h7l5 5v12H6ZM13 3v6h5M9 13h6m-6 3h4",
  image: "M3 3h18v18H3zM3 17l5-5 4 4 4-5 5 5M8 8h.1",
  code: "m8 7-5 5 5 5m8-10 5 5-5 5M14 4l-4 16",
  people:
    "M14 20v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2M12 7a4 4 0 1 1-8 0 4 4 0 1 1 8 0Zm4-3a3.5 3.5 0 0 1 0 7m1 3q5 0 5 5v1",
  more: "M5 12h.1M12 12h.1M19 12h.1",
  lock: "M6 10h12q2 0 2 2v7q0 2-2 2H6q-2 0-2-2v-7q0-2 2-2ZM8 10V7a4 4 0 0 1 8 0v3m-4 5v2",
  shield: "M12 2 3 6v5q0 7 9 11 9-4 9-11V6ZM8 12l3 3 5-6",
  search: "M17 10.5a6.8 6.8 0 1 1-13.6 0 6.8 6.8 0 1 1 13.6 0ZM15.5 15.5l5 5",
  refresh: "M20 10a8 8 0 1 0-.5 6M20 4v6h-6",
  settings:
    "M3 7h3m5 0h10M6 7a2.5 2.5 0 1 0 5 0 2.5 2.5 0 0 0-5 0ZM3 17h10m5 0h3m-8 0a2.5 2.5 0 1 0 5 0 2.5 2.5 0 0 0-5 0Z",
  logout: "M11 3H5q-2 0-2 2v14q0 2 2 2h6M10 12h11m-5-5 5 5-5 5",
  send: "M3 4l18 8-18 8 3-8zM6 12h15",
  stack: "m3 7 9-5 9 5-9 5zM3 12l9 5 9-5M3 17l9 5 9-5",
  mail: "M3 5h18v14H3zM3 6l9 7 9-7",
  copy: "M8 8h12v13H8zM4 16H3V3h12v1",
  clock: "M21 12a9 9 0 1 1-18 0 9 9 0 1 1 18 0ZM12 7v5l4 2",
  key: "M14 7a5 5 0 1 1-2 6l-6 6H3v-3l6-6a5 5 0 0 1 5-3Zm2 3h.1",
  trash: "M3 6h18M9 6V3h6v3M6 6l1 15h10l1-15M10 10v7m4-7v7",
};
export function icon(name, size = 20) {
  const d = paths[name] || paths.files;
  return `<svg aria-hidden="true" width="${size}" height="${size}" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="${name === "more" ? 3.7 : 1.75}" stroke-linecap="round" stroke-linejoin="round"><path d="${d}"/></svg>`;
}
