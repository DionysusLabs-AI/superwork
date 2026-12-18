import React from 'react'

const P = {
  home: <><path d="M3 10.5 12 3l9 7.5" /><path d="M5 9.5V21h14V9.5" /><path d="M9.5 21v-6h5v6" /></>,
  apps: <><rect x="3" y="3" width="7.5" height="7.5" rx="1.2" /><rect x="13.5" y="3" width="7.5" height="7.5" rx="1.2" /><rect x="3" y="13.5" width="7.5" height="7.5" rx="1.2" /><rect x="13.5" y="13.5" width="7.5" height="7.5" rx="1.2" /></>,
  template: <><rect x="3" y="4" width="18" height="16" rx="2" /><path d="M3 9h18M9 9v11" /></>,
  eval: <><path d="M4 20V10M10 20V4M16 20v-7M22 20H2" /></>,
  runs: <><rect x="3" y="4" width="18" height="16" rx="2" /><path d="M10 9l5 3-5 3z" /></>,
  approvals: <><path d="M9 11l2 2 4-4" /><rect x="4" y="4" width="16" height="16" rx="2" /><path d="M8 2h8v4H8z" /></>,
  knowledge: <><path d="M4 5.5A2.5 2.5 0 0 1 6.5 3H20v18H6.5A2.5 2.5 0 0 1 4 18.5z" /><path d="M8 7h8M8 11h8M8 15h5" /></>,
  skills: <><path d="M12 3l1.8 4.2L18 9l-4.2 1.8L12 15l-1.8-4.2L6 9l4.2-1.8z" /><path d="M18.5 15l.9 2.1 2.1.9-2.1.9-.9 2.1-.9-2.1-2.1-.9 2.1-.9z" /></>,
  tools: <><path d="M14 7l3-3 3 3-3 3" /><path d="M9 21l-5-5 3-3 5 5" /><path d="M12.5 8.5 8 13l3 3 4.5-4.5" /><path d="M3 21l3-3" /></>,
  models: <><rect x="6" y="6" width="12" height="12" rx="2" /><path d="M9 2v4M15 2v4M9 18v4M15 18v4M2 9h4M2 15h4M18 9h4M18 15h4" /><rect x="10" y="10" width="4" height="4" rx=".6" /></>,
  memory: <><ellipse cx="12" cy="5" rx="8" ry="3" /><path d="M4 5v7c0 1.7 3.6 3 8 3s8-1.3 8-3V5" /><path d="M4 12v7c0 1.7 3.6 3 8 3s8-1.3 8-3v-7" /></>,
  drive: <><path d="M3 7a2 2 0 0 1 2-2h5l2 2.5h7a2 2 0 0 1 2 2V18a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z" /></>,
  credentials: <><circle cx="8" cy="15" r="4" /><path d="M11 12l8-8M16 7l2 2M13.5 9.5l2 2" /></>,
  prompts: <><path d="M4 6h16M4 11h12M4 16h9" /><path d="M17 15l4 4M21 15l-4 4" /></>,
  usage: <><path d="M4 19V5M4 19h16" /><rect x="7" y="11" width="3" height="5" rx=".5" /><rect x="12" y="7" width="3" height="9" rx=".5" /><rect x="17" y="13" width="3" height="3" rx=".5" /></>,
  billing: <><rect x="3" y="6" width="18" height="13" rx="2" /><path d="M3 10h18M7 15h4" /></>,
  permissions: <><circle cx="9" cy="8" r="3.2" /><path d="M3 20c0-3.3 2.7-5.5 6-5.5s6 2.2 6 5.5" /><path d="M16.5 8.5 18 10l3-3" /></>,
  safety: <><path d="M12 3l8 3v6c0 4.6-3.3 8.2-8 9.5C7.3 20.2 4 16.6 4 12V6z" /><path d="M9 12l2 2 4-4" /></>,
  ops: <><circle cx="12" cy="12" r="3" /><path d="M12 2v3M12 19v3M4.2 4.2l2.1 2.1M17.7 17.7l2.1 2.1M2 12h3M19 12h3M4.2 19.8l2.1-2.1M17.7 6.3l2.1-2.1" /></>,
  audit: <><rect x="5" y="3" width="14" height="18" rx="2" /><path d="M9 8h6M9 12h6M9 16h4" /></>,
  portal: <><path d="M4 5h16v11H8l-4 4z" /><path d="M8 9h8M8 12h5" /></>,
  agents: <><rect x="4" y="7" width="16" height="12" rx="3" /><circle cx="9" cy="13" r="1.2" /><circle cx="15" cy="13" r="1.2" /><path d="M12 3v4M8 19v2M16 19v2" /></>,
  bell: <><path d="M6 9a6 6 0 1 1 12 0c0 4 1.6 5.5 2 6H4c.4-.5 2-2 2-6z" /><path d="M10 19a2 2 0 0 0 4 0" /></>,
  plus: <><path d="M12 5v14M5 12h14" /></>,
  close: <><path d="M6 6l12 12M18 6L6 18" /></>,
  chevron: <><path d="M6 9l6 6 6-6" /></>,
  chevronRight: <><path d="M9 6l6 6-6 6" /></>,
  api: <><path d="M8 4c-2 3-2 13 0 16M16 4c2 3 2 13 0 16" /><path d="M5 9h4M5 15h4M15 9h4M15 15h4" /><path d="M11 8l-2 4h4l-2 4" /></>,
  help: <><circle cx="12" cy="12" r="9" /><path d="M9.5 9a2.5 2.5 0 1 1 3.7 2.2c-.8.5-1.2 1-1.2 2" /><circle cx="12" cy="17" r=".7" fill="currentColor" /></>,
  check: <><path d="M5 12.5l4.5 4.5L19 7.5" /></>,
  upload: <><path d="M12 16V4M7 9l5-5 5 5" /><path d="M4 16v4h16v-4" /></>,
  download: <><path d="M12 4v12M7 11l5 5 5-5" /><path d="M4 20h16" /></>,
  trash: <><path d="M4 7h16M9 7V4h6v3M6 7l1 13h10l1-13" /><path d="M10 11v6M14 11v6" /></>,
  refresh: <><path d="M20 11a8 8 0 1 0-2.3 5.7" /><path d="M20 4v7h-7" /></>,
  search: <><circle cx="11" cy="11" r="7" /><path d="M20 20l-4-4" /></>,
  info: <><circle cx="12" cy="12" r="9" /><path d="M12 11v5" /><circle cx="12" cy="8" r=".8" fill="currentColor" /></>,
  sparkles: <><path d="M12 3l1.7 4.3L18 9l-4.3 1.7L12 15l-1.7-4.3L6 9l4.3-1.7z" /><path d="M19 14l.8 2.2L22 17l-2.2.8L19 20l-.8-2.2L16 17l2.2-.8z" /></>,
  play: <><path d="M7 4l13 8-13 8z" /></>,
  edit: <><path d="M4 20h4L19 9l-4-4L4 16z" /><path d="M13.5 6.5l4 4" /></>,
  filter: <><path d="M3 5h18l-7 8v6l-4 2v-8z" /></>,
  server: <><rect x="3" y="4" width="18" height="7" rx="2" /><rect x="3" y="13" width="18" height="7" rx="2" /><path d="M7 7.5h.01M7 16.5h.01" /></>,
}

export default function Icon({ name, size = 16, className = '', style }) {
  const path = P[name] || P.info
  return (
    <svg className={`icon ${className}`} style={style} width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      {path}
    </svg>
  )
}
