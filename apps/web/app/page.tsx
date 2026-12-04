import Link from "next/link";
import { BackendStatusPanel } from "@/components/backend-status";
import { LineChart } from "@/components/visualization/line-chart";
import { visualizationPreviewFixture } from "@/features/visualization/fixtures";

const capabilities = [
  {
    index: "01",
    title: "Market intelligence",
    description: "Asset discovery and market context from configured data providers.",
    status: "Planned",
  },
  {
    index: "02",
    title: "Quantitative research",
    description: "Indicators, pattern analysis, and reproducible historical research.",
    status: "Planned",
  },
  {
    index: "03",
    title: "Backtesting",
    description: "Strategy simulation with explicit execution costs and data provenance.",
    status: "Planned",
  },
];

export default function HomePage() {
  return (
    <main className="workspace">
      <header className="topbar">
        <Link className="brand" href="/" aria-label="CIP home">
          <span className="brand-mark">C</span>
          <span>CIP</span>
        </Link>
        <div className="topbar-meta">
          <span className="status-dot" aria-hidden="true" />
          <span>Web · local-first</span>
        </div>
      </header>

      <section className="hero" aria-labelledby="page-title">
        <p className="eyebrow">CRYPTO INTELLIGENCE PLATFORM</p>
        <h1 id="page-title">
          Research the market.
          <br />
          <span>Understand the evidence.</span>
        </h1>
        <p className="hero-copy">
          A focused workspace for market intelligence, technical research, and
          quantitative strategy validation.
        </p>
        <BackendStatusPanel />
      </section>

      <section className="capabilities" aria-labelledby="capabilities-title">
        <div className="section-heading">
          <div>
            <p className="eyebrow">PLATFORM MODULES</p>
            <h2 id="capabilities-title">Research capabilities</h2>
          </div>
          <span className="section-count">03 MODULES</span>
        </div>
        <div className="capability-grid">
          {capabilities.map((item) => (
            <article className="capability-card" key={item.index}>
              <div className="card-topline">
                <span className="card-index">{item.index}</span>
                <span className="planned-label">{item.status}</span>
              </div>
              <h3>{item.title}</h3>
              <p>{item.description}</p>
            </article>
          ))}
        </div>
      </section>

      <section className="visualization-section" aria-labelledby="visualization-title">
        <div className="section-heading">
          <div>
            <p className="eyebrow">CHARTING FOUNDATION</p>
            <h2 id="visualization-title">Visualization preview</h2>
          </div>
          <span className="section-count">FIXTURE DATA</span>
        </div>
        <LineChart
          title="Deterministic sample series"
          description="A presentation-only fixture used to validate chart rendering and data states."
          seriesLabel="Illustrative values"
          sourceLabel="NOT MARKET DATA"
          points={visualizationPreviewFixture}
        />
      </section>

      <footer className="footer">
        <span>LOCAL-FIRST · WEB PRIMARY</span>
        <span>Research tooling, not financial advice.</span>
      </footer>
    </main>
  );
}
