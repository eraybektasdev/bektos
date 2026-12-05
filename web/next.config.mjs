const nextConfig = {
  output: "export",
  async rewrites() { return process.env.NODE_ENV === "development" ? [{ source: "/api/:p*", destination: "http://127.0.0.1:8443/api/:p*" }] : []; },
};
export default nextConfig;
