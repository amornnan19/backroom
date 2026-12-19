import { Grid, Segmented, Typography } from "antd";
import { useNavigate } from "react-router";
import { branchLabel, useBranchPath, useShellBranch } from "../../branch";

export type StockView = "levels" | "movements";

const paths: Record<StockView, string> = {
  levels: "/stock",
  movements: "/stock/movements",
};

// The top of both stock pages: the heading, the branch, and the switch between
// the levels and the movements. The switch changes the path, so the URL says
// which view is open; each view starts with its own filters.
export function StockHeader({ view }: { view: StockView }) {
  const { active } = useShellBranch();
  const branchPath = useBranchPath();
  const navigate = useNavigate();
  const phone = Grid.useBreakpoint().sm === false;
  return (
    <>
      <Typography.Title level={2} style={{ margin: 0 }}>
        Stock
      </Typography.Title>
      {active ? (
        <Typography.Paragraph type="secondary" style={{ margin: "4px 0 0" }}>
          Branch: {branchLabel(active)}
        </Typography.Paragraph>
      ) : null}
      <Segmented<StockView>
        aria-label="Stock view"
        size={phone ? "large" : "middle"}
        style={{ marginTop: 16 }}
        value={view}
        options={[
          { value: "levels", label: "Levels" },
          { value: "movements", label: "Movements" },
        ]}
        onChange={(next) => {
          if (next !== view) {
            navigate(branchPath(paths[next]));
          }
        }}
      />
    </>
  );
}
