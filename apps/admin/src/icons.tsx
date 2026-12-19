// Drawn here because `@ant-design/icons` is not a dependency of this app. Each
// icon is on a 16 by 16 grid and takes the text colour. A filled icon is one
// path; an outline icon is strokes of 1.5 on the same grid, like Ant Design's
// outlined family. `className` is passed on: Ant Design's `Menu` clones its
// item icon with the class `ant-menu-item-icon`, which is what its collapsed
// sider hides the label next to; an icon that drops it leaves the label showing.
export function Icon({
  path,
  outline,
  className,
}: {
  path: string;
  outline?: boolean;
  className?: string;
}) {
  return (
    <svg
      className={className}
      aria-hidden="true"
      focusable="false"
      viewBox="0 0 16 16"
      width="1em"
      height="1em"
      {...(outline
        ? {
            fill: "none",
            stroke: "currentColor",
            strokeWidth: 1.5,
            strokeLinecap: "round" as const,
            strokeLinejoin: "round" as const,
          }
        : { fill: "currentColor", fillRule: "evenodd" as const })}
    >
      <path d={path} />
    </svg>
  );
}

export const userPath =
  "M8 8a3 3 0 1 0 0-6 3 3 0 0 0 0 6Zm0 1.5c-2.7 0-5 1.4-5 3.2V14h10v-1.3c0-1.8-2.3-3.200-5-3.200Z";
export const caretPath = "M4 6l4 4 4-4-1-1-3 3-3-3z";
export const plusPath =
  "M7.25 2.5h1.5v4.75h4.75v1.5H8.75v4.75h-1.5V8.75H2.5v-1.5h4.75z";
export const searchPath =
  "M6.75 1.5a5.25 5.25 0 0 1 4.1 8.54l3.6 3.6-1.06 1.06-3.6-3.6A5.25 5.25 0 1 1 6.75 1.5Zm0 1.5a3.75 3.75 0 1 0 0 7.5 3.75 3.75 0 0 0 0-7.5Z";

// Outline icons (stroke 1.5).
export const editPath =
  "M2.75 13.25l.6-3.1 7.3-7.3a1.4 1.4 0 0 1 2 0l.5.5a1.4 1.4 0 0 1 0 2l-7.3 7.3-3.1.6ZM9.25 4.25l2.5 2.5";
export const deletePath =
  "M2.5 4h11M6 4V2.5h4V4M3.75 4l.6 8.9a1 1 0 0 0 1 .85h5.3a1 1 0 0 0 1-.85l.6-8.9M6.5 7v4M9.5 7v4";
// An arrow rising from a tray: replace a file by uploading another.
export const uploadPath = "M8 10.5v-8M5 5.25l3-3 3 3M2.5 9.5v4h11v-4";
// A closed padlock: a permission the user cannot grant.
export const lockPath =
  "M4 7.25h8v6.25H4zM5.75 7.25V5a2.25 2.25 0 0 1 4.5 0v2.25";
export const gridPath =
  "M2.5 2.5h4.5v4.5H2.5zM9 2.5h4.5v4.5H9zM2.5 9h4.5v4.5H2.5zM9 9h4.5v4.5H9z";
export const truckPath =
  "M1.5 3.75h8v7h-8zM9.5 6.5h2.6l2.4 2.5v1.75h-5M3 12a1.5 1.5 0 1 0 3 0 1.5 1.5 0 0 0-3 0ZM10 12a1.5 1.5 0 1 0 3 0 1.5 1.5 0 0 0-3 0Z";

// A stack of boxes: the stock levels.
export const boxesPath =
  "M1.75 8.25h5v5.5h-5zM9.25 8.25h5v5.5h-5zM5.5 2.25h5v5.5h-5z";

// A folder holding a small branch: the categories tree.
export const folderTreePath =
  "M1.75 3.25h4.25l1.25 1.5h7v8h-12.5zM4.5 7.25v3.25h3M4.5 8.75h3";

// A price tag with its hole: the products.
export const tagPath =
  "M2.5 2.5h5.1l6 6a1 1 0 0 1 0 1.4l-3.7 3.7a1 1 0 0 1-1.4 0l-6-6zM5.4 5.4h.01";

// A funnel: the filters.
export const filterPath = "M2 3h12l-4.5 5.5V13l-3-1.5V8.5z";

// Filled icons: six dots as a drag handle, three as "more".
export const dragHandlePath =
  "M6 2.75a1.25 1.25 0 1 1 0 2.5 1.25 1.25 0 0 1 0-2.5ZM10 2.75a1.25 1.25 0 1 1 0 2.5 1.25 1.25 0 0 1 0-2.5ZM6 6.75a1.25 1.25 0 1 1 0 2.5 1.25 1.25 0 0 1 0-2.5ZM10 6.75a1.25 1.25 0 1 1 0 2.5 1.25 1.25 0 0 1 0-2.5ZM6 10.75a1.25 1.25 0 1 1 0 2.5 1.25 1.25 0 0 1 0-2.5ZM10 10.75a1.25 1.25 0 1 1 0 2.5 1.25 1.25 0 0 1 0-2.5Z";
export const morePath =
  "M3 6.75a1.25 1.25 0 1 1 0 2.5 1.25 1.25 0 0 1 0-2.5ZM8 6.75a1.25 1.25 0 1 1 0 2.5 1.25 1.25 0 0 1 0-2.5ZM13 6.75a1.25 1.25 0 1 1 0 2.5 1.25 1.25 0 0 1 0-2.5Z";

// The sider's icons, as Refine's resource `meta.icon` wants them.
export const shieldPath =
  "M8 1.5l5.5 2v4.2c0 3.2-2.2 5.6-5.5 6.8-3.3-1.2-5.5-3.6-5.5-6.8V3.5z";
export const dashboardIcon = <Icon path={gridPath} outline />;
export const supplierIcon = <Icon path={truckPath} outline />;
export const categoryIcon = <Icon path={folderTreePath} outline />;
export const productIcon = <Icon path={tagPath} outline />;
export const stockIcon = <Icon path={boxesPath} outline />;
export const roleIcon = <Icon path={shieldPath} outline />;
// Two heads: the staff.
export const peoplePath =
  "M5.75 7.25a2.25 2.25 0 1 0 0-4.5 2.25 2.25 0 0 0 0 4.5ZM1.5 13.25c0-2.1 1.9-3.5 4.25-3.5s4.25 1.4 4.25 3.5M10.5 3a2.25 2.25 0 0 1 0 4.25M11.5 9.9c1.7.35 3 1.5 3 3.35";
export const staffIcon = <Icon path={peoplePath} outline />;
