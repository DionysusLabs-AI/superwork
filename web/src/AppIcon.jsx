/**
 * SuperWork 品牌标识 / 应用图标。
 * 扁平几何单色字形：品牌蓝 #1f6feb 圆角底 + 白色等线宽 SW 连写字形，
 * 在浅色顶栏、深色登录背景、浏览器标签页及圆形头像裁切下都能清晰辨识。
 */
const MARK_PATH = 'M 70.77 346.00 L 152.81 346.00 A 52.75 52.75 0 0 0 152.81 240.50 L 123.52 240.50 A 21.75 21.75 0 0 1 123.52 197.00 L 189.39 197.00 A 21.75 21.75 0 0 1 210.26 212.60 L 249.61 346.00 L 281.93 346.00 L 318.87 220.78 L 355.81 346.00 L 388.13 346.00 L 441.23 166.00 L 408.91 166.00 L 371.97 291.22 L 335.03 166.00 L 302.71 166.00 L 265.77 291.22 L 239.99 203.82 A 52.75 52.75 0 0 0 189.39 166.00 L 123.52 166.00 A 52.75 52.75 0 0 0 123.52 271.50 L 152.81 271.50 A 21.75 21.75 0 0 1 152.81 315.00 L 70.77 315.00 Z'

export function SwMark({ size = 32, radius = 0.24, className = '', title = 'SuperWork' }) {
  return (
    <svg width={size} height={size} viewBox="0 0 512 512" fill="none" className={`sw-mark ${className}`} role="img" aria-label={title}>
      <rect width="512" height="512" rx={Math.round(512 * radius * 100) / 100} fill="#1f6feb" />
      <path fill="#ffffff" d={MARK_PATH} />
    </svg>
  )
}

/** 应用图标：当前所有应用统一使用 SW 品牌标识（后续可按应用配置替换）。 */
export function AppIcon({ size = 36, className = '', radius = 0.24 }) {
  return <SwMark size={size} radius={radius} className={`app-icon ${className}`} title="应用图标" />
}

export default SwMark
