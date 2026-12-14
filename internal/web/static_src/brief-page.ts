// Loaded only by this workspace; shared reading does not initialize it.
import { initDailyBrief } from "./daily-brief";
import { enhanceBriefCards } from "./brief-experience";
import { initSinceReview } from "./daily-brief-since-review";

initDailyBrief();
initSinceReview();
enhanceBriefCards(document);
