import type { Backend } from "./backend";
import { accountMethods } from "./mock-backend-account";
import { fileMethods } from "./mock-backend-files";
import { secretMethods } from "./mock-backend-secrets";

export { validEnvironmentName } from "./mock-state";

/** The browser preview's backend: an in-memory workspace that behaves like desktop.Service. */
export const mockBackend: Backend = { ...accountMethods, ...secretMethods, ...fileMethods };
