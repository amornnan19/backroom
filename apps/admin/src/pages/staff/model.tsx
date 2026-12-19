import { Tag } from "antd";
import dayjs from "dayjs";
import type { Invitation, StaffMember } from "../../api";

export function formatDate(iso: string): string {
  return dayjs(iso).format("D MMM YYYY, HH:mm");
}

// `BKK · manager`: one assignment as the list shows it.
export function assignmentLabel(a: StaffMember["branches"][number]): string {
  return `${a.branch.code} · ${a.role.name}`;
}

export function ActiveTag({ active }: { active: boolean }) {
  return (
    <Tag color={active ? "green" : "default"}>
      {active ? "Active" : "Inactive"}
    </Tag>
  );
}

const statusTags: Record<
  Invitation["status"],
  { text: string; color: string }
> = {
  pending: { text: "Pending", color: "blue" },
  expired: { text: "Expired", color: "orange" },
  accepted: { text: "Accepted", color: "green" },
  revoked: { text: "Revoked", color: "default" },
};

export function InvitationTag({ status }: { status: Invitation["status"] }) {
  const tag = statusTags[status];
  return <Tag color={tag.color}>{tag.text}</Tag>;
}

// An invitation that can still be acted on (resent or revoked).
export function isOpen(invitation: Invitation): boolean {
  return invitation.status === "pending" || invitation.status === "expired";
}
