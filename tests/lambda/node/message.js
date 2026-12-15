import { upperCase } from "upper-case";

export function message(method, path) {
  return `${upperCase(method)} ${path} from Node.js`;
}
