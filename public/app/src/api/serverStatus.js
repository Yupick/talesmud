import axios from "axios";
import { backend } from "./base.js";

function auth(token) {
  return { headers: { Authorization: `Bearer ${token}` } };
}

export function getServerMetrics(token) {
  return axios.get(`${backend}/admin/server/metrics`, auth(token)).then((res) => res.data);
}

export function reloadWorldIndex(token) {
  return axios
    .post(`${backend}/admin/server/reload-world`, { confirm: true }, auth(token))
    .then((res) => res.data);
}
