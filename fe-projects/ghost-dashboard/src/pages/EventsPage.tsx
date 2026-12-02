import { EventsView } from "../features/events/EventsView";
import { gits } from "../theme/gitsUi";

export default function EventsPage() {
  return (
    <div>
      <div className="mb-6">
        <h1 className={gits.pageTitle}>Events</h1>
        <p className={gits.pageSub}>
          GitS engine event log — filter by kind, agent, importance; click a row
          for full JSON.
        </p>
      </div>
      <EventsView />
    </div>
  );
}
