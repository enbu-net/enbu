import { Text } from "./ui";
import { WarningCode, type Warning } from "../lib/types";
import { m } from "../paraglide/messages";

/** What went wrong without failing an operation, in the UI's own words. */
export function warningText(warning: Warning): string {
  const path = warning.path ?? "";
  switch (warning.code) {
    case WarningCode.WarningGitignore:
      return m.warning_gitignore();
    case WarningCode.WarningRemove:
      return m.warning_remove({ path });
    case WarningCode.WarningWriteBack:
      return m.warning_write_back({ path });
    case WarningCode.WarningSoftwareIdentity:
      return m.warning_software_identity();
    case WarningCode.$zero:
      return "";
  }
}

/** The warnings an operation returned, one line each. */
export function WarningList({ warnings }: { warnings: Warning[] }) {
  return (
    <>
      {warnings.map((warning) => (
        <Text key={`${warning.code}:${warning.path ?? ""}`} fontSize="sm" color="status.danger">
          {warningText(warning)}
        </Text>
      ))}
    </>
  );
}
